package ebpf

import (
	"testing"
	"time"
)

func TestEngineStopWaitsForBackgroundWork(t *testing.T) {
	probe, ids, collector, forensics := NewProbe(), NewSecurityIDS(), NewMultiNodeCollector(), NewForensicsManager()
	probe.SetSubsystems(ids, forensics, collector)
	engine := &Engine{Probe: probe, IDS: ids, Collector: collector, Forensics: forensics}
	engine.Start()

	release := make(chan struct{})
	engine.background.Go(func() { <-release })
	stopped := make(chan struct{})
	go func() { engine.Stop(); close(stopped) }()

	select {
	case <-stopped:
		t.Fatal("Stop returned while background work was still running")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case <-stopped:
	case <-time.After(30 * time.Second):
		t.Fatal("Stop did not return after the background work finished")
	}
	engine.Stop() // stopping twice is harmless
}
