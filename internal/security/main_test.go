package security

import (
	"os"
	"testing"

	"github.com/gubernator-org/gubernator/internal/ebpf"
)

// The OWASP evaluation starts the eBPF engine, whose background loop reads the global
// database every few seconds while the tests keep replacing it. The evaluation only
// needs the engine's data, so stop the loop before the first test.
func TestMain(m *testing.M) {
	ebpf.GetEngine().Stop()
	os.Exit(m.Run())
}
