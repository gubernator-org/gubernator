package unikernel

import (
	"os"
	"os/exec"
	"strings"
)

// NodeCapabilities describes the container and unikernel runtime capabilities
// detected on a Centurion host.
type NodeCapabilities struct {
	DockerAvailable    bool   `json:"docker_available"`
	UnikernelAvailable bool   `json:"unikernel_available"`
	UnikernelDriver    string `json:"unikernel_driver"`
	KraftVersion       string `json:"kraft_version,omitempty"`
	QemuAvailable      bool   `json:"qemu_available"`
	KVMAvailable       bool   `json:"kvm_available"`
	BridgeName         string `json:"bridge_name"`
}

// DetectLocalCapabilities probes the local host for Docker, Unikraft (kraft),
// QEMU hypervisors, and hardware KVM acceleration.
func DetectLocalCapabilities() NodeCapabilities {
	driver := strings.TrimSpace(os.Getenv("GBNT_UNIKERNEL_DRIVER"))
	if driver == "" {
		driver = "kraft"
	}
	bridge := strings.TrimSpace(os.Getenv("GBNT_UNIKERNEL_BRIDGE"))
	if bridge == "" {
		bridge = "gbnt-uk0"
	}

	_, dockerErr := exec.LookPath("docker")
	kraftPath, kraftErr := exec.LookPath("kraft")
	_, qemuX86Err := exec.LookPath("qemu-system-x86_64")
	_, qemuArmErr := exec.LookPath("qemu-system-aarch64")

	qemuAvailable := qemuX86Err == nil || qemuArmErr == nil
	kvmAvailable := checkKVMAccess()

	kraftVersion := ""
	if kraftErr == nil && kraftPath != "" {
		if out, err := exec.Command(kraftPath, "version").Output(); err == nil {
			kraftVersion = strings.TrimSpace(strings.Split(string(out), "\n")[0])
		}
	}

	ukAvailable := kraftErr == nil || qemuAvailable
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GBNT_UNIKERNEL_ENABLED"))) {
	case "true", "1", "yes":
		ukAvailable = true
	case "false", "0", "no":
		ukAvailable = false
	}

	return NodeCapabilities{
		DockerAvailable:    dockerErr == nil,
		UnikernelAvailable: ukAvailable,
		UnikernelDriver:    driver,
		KraftVersion:       kraftVersion,
		QemuAvailable:      qemuAvailable,
		KVMAvailable:       kvmAvailable,
		BridgeName:         bridge,
	}
}

func checkKVMAccess() bool {
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("GBNT_UNIKERNEL_KVM"))); v == "true" || v == "1" {
		return true
	} else if v == "false" || v == "0" {
		return false
	}
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// PopulateRuntimeLabels writes standardized Gubernator runtime capability labels
// onto the given node label map.
func PopulateRuntimeLabels(labels map[string]string, caps NodeCapabilities) {
	if labels == nil {
		return
	}
	if caps.DockerAvailable {
		labels["gbnt.node.runtime.docker"] = "true"
	} else {
		labels["gbnt.node.runtime.docker"] = "false"
	}

	if caps.UnikernelAvailable {
		labels["gbnt.node.runtime.unikernel"] = "true"
	} else {
		labels["gbnt.node.runtime.unikernel"] = "false"
	}

	if caps.UnikernelDriver != "" {
		labels["gbnt.node.unikernel.driver"] = caps.UnikernelDriver
	} else {
		labels["gbnt.node.unikernel.driver"] = "kraft"
	}

	if caps.KVMAvailable {
		labels["gbnt.node.unikernel.kvm"] = "true"
	} else {
		labels["gbnt.node.unikernel.kvm"] = "false"
	}
}
