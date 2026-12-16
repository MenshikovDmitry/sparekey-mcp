package proxy

import "testing"

func TestRedactSignedURLs(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"updateContentUrl":"https://m.example/models/a/model_files/b.stl?sig=eyJfcmFpbHMi--abc"}`,
			`{"updateContentUrl":"https://m.example/models/a/model_files/b.stl?sig=[REDACTED]"}`},
		{`https://s3.example/b/k?X-Amz-Algorithm=AWS4&X-Amz-Credential=AKIA%2F1&X-Amz-Signature=deadbeef`,
			`https://s3.example/b/k?X-Amz-Algorithm=AWS4&X-Amz-Credential=[REDACTED]&X-Amz-Signature=[REDACTED]`},
		{`"u":"https:\/\/a\/b?sv=2024&sig=abc%3D&se=1"`, `"u":"https:\/\/a\/b?sv=2024&sig=[REDACTED]&se=1"`},
		{`<a href="/f?a=1&amp;token=xyz">`, `<a href="/f?a=1&amp;token=[REDACTED]">`},
		// paging and ordinary parameters stay
		{`/items?page=2&page_token=abc&cursor=def&per_page=50`, `/items?page=2&page_token=abc&cursor=def&per_page=50`},
		{`no query here: token=abc`, `no query here: token=abc`},
	}
	for _, c := range cases {
		got, hit := RedactSignedURLs(c.in)
		if got != c.want {
			t.Errorf("RedactSignedURLs(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
		if hit != (c.in != c.want) {
			t.Errorf("hit=%v for %q", hit, c.in)
		}
	}
}
