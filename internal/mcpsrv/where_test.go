package mcpsrv

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const rows = `{"total":4,"data":[{"id":1,"status":"ok","size":5,"tags":["a"],"owner":{"name":"Ann"}},{"id":2,"status":"FAULT","size":12,"tags":["b","hot"],"owner":{"name":"Bob"}},{"id":3,"status":"fault","size":3},{"id":4,"status":"ok","size":40,"tags":["hot"],"owner":{"name":"Ann Lee"}}]}`

func ids(t *testing.T, v any) string {
	t.Helper()
	got, err := pick(v, "data.id")
	if err != nil {
		t.Fatal(err)
	}
	return renderJSON(got)
}

func TestWhere(t *testing.T) {
	for expr, want := range map[string]string{
		"data.*.status=fault":                   `[2,3]`, // case-insensitive
		"data.status=fault":                     `[2,3]`, // no *: the first list on the path
		"data.*.status != fault":                `[1,4]`,
		"data.*.size>10":                        `[2,4]`,
		"data.*.size<5":                         `[3]`,
		"data.*.size>=12":                       `[2,4]`,
		"data.*.status=ok AND data.*.size>10":   `[4]`,
		"data.*.status=ok and data.*.size > 10": `[4]`,
		"data.*.tags=hot":                       `[2,4]`, // any element of a list field
		"data.*.owner.name contains ann":        `[1,4]`,
		`data.*.owner.name="Ann Lee"`:           `[4]`,
		"data.*.owner.name!=Ann":                `[2,3,4]`, // a missing field is not equal
		"data.*.id==3":                          `[3]`,
	} {
		v, w, err := applyWhere(dec(t, rows), expr)
		if err != nil {
			t.Errorf("%s: %v", expr, err)
			continue
		}
		if got := ids(t, v); got != want {
			t.Errorf("%s = %s, want %s", expr, got, want)
		}
		if w.total != 4 {
			t.Errorf("%s: total %d", expr, w.total)
		}
	}
}

func TestWhereTopLevelAndNested(t *testing.T) {
	v, w, err := applyWhere(dec(t, `[{"s":"a"},{"s":"b"}]`), "s=b")
	if err != nil || renderJSON(v) != `[{"s":"b"}]` || w.matched() != "1 of 2 rows" {
		t.Fatalf("top level: %s %+v %v", renderJSON(v), w, err)
	}
	// The last * is the list: lines are filtered inside every item.
	doc := `{"items":[{"n":1,"lines":[{"sku":"x"},{"sku":"y"}]},{"n":2,"lines":[{"sku":"y"}]}]}`
	v, w, err = applyWhere(dec(t, doc), "items.*.lines.*.sku=y")
	if err != nil || renderJSON(v) != `{"items":[{"n":1,"lines":[{"sku":"y"}]},{"n":2,"lines":[{"sku":"y"}]}]}` || w.matched() != "2 of 3 rows" {
		t.Fatalf("nested: %s %+v %v", renderJSON(v), w, err)
	}
	// Without *, the items are filtered by any of their lines.
	v, _, err = applyWhere(dec(t, doc), "items.lines.sku=x")
	if err != nil || renderJSON(v) != `{"items":[{"n":1,"lines":[{"sku":"x"},{"sku":"y"}]}]}` {
		t.Fatalf("any line: %s %v", renderJSON(v), err)
	}
}

func TestWhereErrors(t *testing.T) {
	for expr, want := range map[string]string{
		"data.*.status":        "no operator",
		"nope.*.x=1":           `no key "nope"`,
		"data.*.colour=red":    "no row has colour",
		"total=4":              "no list",
		"data.*.{id}=1":        "plain dotted keys",
		"data.*.status=ok AND": "empty condition",
		"data=1":               "name the field",
	} {
		_, _, err := applyWhere(dec(t, rows), expr)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", expr, err, want)
		}
	}
	_, w, err := applyWhere(dec(t, rows), "data.*.status=broken")
	if err != nil || w.kept != 0 || !strings.Contains(w.noMatch, "values in status: FAULT, fault, ok") {
		t.Errorf("no match: %+v %v", w, err)
	}
}

// http_get over MCP: where, select, the deprecated pick, tidy on by default,
// and the schema agents see.
func TestWhereSelectOverMCP(t *testing.T) {
	e, svc, _ := fileRig(t)
	u, err := e.S.UpsertUser("owner", "x", "admin")
	if err != nil {
		t.Fatal(err)
	}
	e.S.DB.Exec(`UPDATE services SET owner_id=? WHERE id=?`, u.ID, svc.ID)
	srv := httptest.NewServer(Handler(e, Options{}))
	t.Cleanup(srv.Close)
	plain, k := NewAgentKey(u.ID, "test")
	if err := e.S.AddAgentKey(k); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearer{plain}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func(args map[string]any) string {
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "http_get", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return r.Content[0].(*mcp.TextContent).Text
	}
	out := call(map[string]any{"service": "api", "path": "/rows", "where": "data.*.status=fault", "select": "data.{id,size}"})
	if !strings.Contains(out, "matched: 2 of 4 rows") || !strings.Contains(out, "2\t12\n3\t3") {
		t.Fatalf("where+select (tidy by default): %s", out)
	}
	out = call(map[string]any{"service": "api", "path": "/rows", "pick": "data.0.size", "tidy": false})
	if !strings.Contains(out, `"5.500"`) {
		t.Fatalf("pick alias, tidy off: %s", out)
	}
	out = call(map[string]any{"service": "api", "path": "/rows", "where": "data.*.colour=red"})
	if !strings.Contains(out, "where failed") || !strings.Contains(out, "select and where guide") {
		t.Fatalf("bad where: %s", out)
	}
	out = call(map[string]any{"service": "api", "path": "/rows", "select": "data.{nope}"})
	if !strings.Contains(out, "select failed") || !strings.Contains(out, "select and where guide") {
		t.Fatalf("bad select: %s", out)
	}
	if strings.Contains(call(map[string]any{"service": "api", "path": "/rows"}), "guide") {
		t.Fatal("guide shown without a failure")
	}

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range tools.Tools {
		if tl.Name != "http_get" {
			continue
		}
		b, _ := json.Marshal(tl.InputSchema)
		s := string(b)
		if !strings.Contains(s, `"pick":{"deprecated":true,"type":"string"}`) || !strings.Contains(s, `"where":{`) || !strings.Contains(s, `"type":"boolean"`) || !strings.Contains(s, `"additionalProperties":false`) {
			t.Fatalf("schema: %s", s)
		}
		if n := len(s) + len(tl.Description); n > 1700 {
			t.Errorf("http_get description and schema are %d chars; keep them short", n)
		}
	}
}

func FuzzWhere(f *testing.F) {
	for _, s := range []string{"data.*.status=fault", "*.size>3 AND *.tags=hot", "data.owner.name contains 'a'", "x=", "=1", "data.*.*.a!=b"} {
		f.Add(s)
	}
	doc, _ := decodeOrdered([]byte(rows))
	f.Fuzz(func(t *testing.T, expr string) {
		applyWhere(doc, expr) // must not panic
	})
}

func TestWhereOrderingSkipsNonNumbers(t *testing.T) {
	doc := `{"data":[{"id":1,"size":12},{"id":2,"size":null},{"id":3,"size":"n/a"},{"id":4,"size":true}]}`
	v, _, err := applyWhere(dec(t, doc), "data.*.size>10")
	if err != nil || ids(t, v) != `[1]` {
		t.Fatalf("size>10: %s %v", ids(t, v), err)
	}
	v, _, err = applyWhere(dec(t, `{"data":[{"id":1,"d":"2026-02-01"},{"id":2,"d":null}]}`), "data.*.d>2026-01-01")
	if err != nil || ids(t, v) != `[1]` {
		t.Fatalf("date: %s %v", ids(t, v), err)
	}
}

func TestWhereSkipsWrapper(t *testing.T) {
	v, w, err := applyWhere(dec(t, rows), "*.status=fault")
	if err != nil || ids(t, v) != `[2,3]` || w.total != 4 {
		t.Fatalf("*.status: %s %+v %v", renderJSON(v), w, err)
	}
}
