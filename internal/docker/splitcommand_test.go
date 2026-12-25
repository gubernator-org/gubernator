package docker

import (
	"slices"
	"testing"

	"github.com/gubernator-org/gubernator/internal/db"
)

func TestSplitCommandScalar(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"   ", nil},
		{"caddy run", []string{"caddy", "run"}},
		{"  a \t b  ", []string{"a", "b"}},
		{`nginx -g 'daemon off;'`, []string{"nginx", "-g", "daemon off;"}},
		{`sh -c "echo hi && ls"`, []string{"sh", "-c", "echo hi && ls"}},
		{`a\ b`, []string{"a b"}},
		{`'it'\''s'`, []string{"it's"}},
		{`"a \"b\" \$c \\ \d"`, []string{`a "b" $c \ \d`}},
		{`'\d+ \\'`, []string{`\d+ \\`}},
		{`--save '' --x ""`, []string{"--save", "", "--x", ""}},
		{"a\nb\n", []string{"a", "b"}},
		{"a \\\nb", []string{"a", "b"}},
		{"echo café 日本", []string{"echo", "café", "日本"}},
		{"echo $$HOME ${X}", []string{"echo", "$$HOME", "${X}"}},
	}
	for _, c := range cases {
		if got := SplitCommand(c.in); !slices.Equal(got, c.want) {
			t.Errorf("SplitCommand(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestHealthcheckArgsQuoting(t *testing.T) {
	cases := []struct {
		test []string
		want string
	}{
		{[]string{"CMD", "curl", "-f", "http://localhost/health?a=1&b=2"}, `curl -f 'http://localhost/health?a=1&b=2'`},
		{[]string{"CMD", "test", "$HOME", ""}, `test '$HOME' ''`},
		{[]string{"CMD", "grep", `a;b|c`, "/tmp/x"}, `grep 'a;b|c' /tmp/x`},
		{[]string{"CMD", "pg_isready", "-U", "postgres"}, "pg_isready -U postgres"},
		{[]string{"CMD-SHELL", "curl -f http://x?a&b || exit 1"}, "curl -f http://x?a&b || exit 1"},
	}
	for _, c := range cases {
		args := HealthcheckArgs(&db.HealthcheckConfig{Test: c.test})
		if want := []string{"--health-cmd", c.want}; !slices.Equal(args, want) {
			t.Errorf("HealthcheckArgs(%q) = %q, want %q", c.test, args, want)
		}
	}
}
