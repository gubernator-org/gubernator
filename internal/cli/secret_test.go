package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// secretRequests runs fn against a fake Manager and returns the requests it received.
func secretRequests(t *testing.T, fn func()) (paths []string, bodies []map[string]string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		paths, bodies = append(paths, r.URL.RequestURI()), append(bodies, body)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GBNT_API_TOKEN", "test-token")
	saveConfig(ContextConfig{CurrentContext: "test", Contexts: []ConfigContext{{Name: "test", Server: srv.URL}}})
	fn()
	return paths, bodies
}

// "secret ls" and "secret set" share the --scope variable, so the default of one is
// the default of both.
func TestSecretCommandsWithoutScopeFlag(t *testing.T) {
	paths, bodies := secretRequests(t, func() {
		secretLsCmd.Run(secretLsCmd, nil)
		secretSetCmd.Run(secretSetCmd, []string{"DB_PASSWORD", "value"})
	})
	if len(paths) != 2 {
		t.Fatalf("got requests %v, want 2", paths)
	}
	if paths[0] != "/v1/secrets" {
		t.Errorf("ls requested %q, want every scope", paths[0])
	}
	if scope := bodies[1]["scope"]; scope != "" {
		t.Errorf("set sent scope %q, want it left to the server", scope)
	}
}
