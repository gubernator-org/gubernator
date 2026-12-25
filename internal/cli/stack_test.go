package cli

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestPrintComposeWarnings(t *testing.T) {
	var resp map[string]interface{}
	if err := json.Unmarshal([]byte(`{"warnings":["first","second"]}`), &resp); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	printComposeWarnings(&out, resp)
	if want := "⚠️  first\n⚠️  second\n"; out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
	out.Reset()
	printComposeWarnings(&out, map[string]interface{}{})
	if out.Len() != 0 {
		t.Fatalf("got %q without warnings", out.String())
	}
}
