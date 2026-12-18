package mcpsrv

import (
	"context"
	"strings"
	"testing"
)

// Search shows path notes: on the matching row when the note's path is an
// allowed operation, else listed below, and says when one may be out of date.
func TestSearchNotes(t *testing.T) {
	e, svc, _ := fileRig(t) // GET /*, GET /files/*, POST /upload
	ctx := context.Background()
	e.S.SetPathNote(svc.ID, "POST", "/upload", "multipart, field file", "claude")
	e.S.SetPathNote(svc.ID, "GET", "/files/{id}", "id from the upload answer", "")
	for range 3 {
		e.S.NoteFailed(svc.ID, "GET", "/files/{id}")
	}
	res, err := search(ctx, e, searchIn{Service: "api"})
	if err != nil {
		t.Fatal(err)
	}
	out := resultText(text(res))
	t.Log(out)
	for _, want := range []string{"multipart, field file", "GET /files/{id} (note, may be out of date): id from the upload answer", "note_hint"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	// A method filter leaves out notes on other methods.
	res, _ = search(ctx, e, searchIn{Service: "api", Method: "POST"})
	if out := resultText(text(res)); strings.Contains(out, "/files/{id}") {
		t.Errorf("POST search shows a GET note: %s", out)
	}
}
