package docker

import (
	"math/rand"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

var argvCases = [][]string{
	{"redis-server", "--save", ""},
	{"grep", `\d+`},
	{"echo", "café", "日本語", "🚀"},
	{"sh", "-c", "echo 'a' \"b\" && echo $HOME; ls | wc > /tmp/x"},
	{"nginx", "-g", "daemon off;"},
	{"printf", "a\nb", "\n", "\t", " "},
	{"", "", ""},
	{`'`, `"`, `\`, `\\`, "a\\\nb", "`id`", "#x", "~", "*", "(", ")", "<", "&"},
}

func TestJoinCommandRoundTrip(t *testing.T) {
	for _, argv := range argvCases {
		joined := JoinCommand(argv)
		if got := SplitCommand(joined); !slices.Equal(got, argv) {
			t.Errorf("SplitCommand(%q) = %q, want %q", joined, got, argv)
		}
	}
}

func TestJoinCommandQuotesOnlyWhenNeeded(t *testing.T) {
	argv := []string{"redis-server", "--appendonly", "yes", "--dir=/data", "user@host:80", "café"}
	if got, want := JoinCommand(argv), strings.Join(argv, " "); got != want {
		t.Errorf("JoinCommand = %q, want %q", got, want)
	}
}

func TestJoinCommandRandomRoundTrip(t *testing.T) {
	alphabet := []string{"a", " ", "\t", "\n", "\r", "'", `"`, `\`, "$", "`", "&", ";", "*", "#", "é", "界", "\xff"}
	rng := rand.New(rand.NewSource(1))
	for n := 0; n < 5000; n++ {
		argv := make([]string, 1+rng.Intn(4))
		for i := range argv {
			for j := rng.Intn(8); j > 0; j-- {
				argv[i] += alphabet[rng.Intn(len(alphabet))]
			}
		}
		joined := JoinCommand(argv)
		if got := SplitCommand(joined); !slices.Equal(got, argv) {
			t.Fatalf("SplitCommand(%q) = %q, want %q", joined, got, argv)
		}
	}
}

// Checks the quoting against a real shell, as used by --health-cmd.
func TestJoinCommandThroughShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}
	argv := []string{"http://localhost/health?a=1&b=2", "$HOME", "", `\d+`, "a'b\"c", "x;y|z", "*", "~", "#", "a\nb", "café"}
	out, err := exec.Command(sh, "-c", `printf '[%s]' `+JoinCommand(argv)).Output()
	if err != nil {
		t.Fatalf("sh: %v", err)
	}
	if want := "[" + strings.Join(argv, "][") + "]"; string(out) != want {
		t.Errorf("shell saw %q, want %q", out, want)
	}
}
