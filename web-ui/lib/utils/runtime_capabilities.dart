/// Runtime capability matrix for Dual-Runtime (Docker + Unikernel + Hybrid) UI adaptation.
library;

class RuntimeCapabilities {
  final String runtime;
  final bool isDocker;
  final bool isUnikernel;
  final bool isHybrid;
  final bool supportsShell;
  final bool supportsPause;
  final bool supportsCpuAutoscale;
  final bool supportsGpuAutoscale;
  final bool supportsLogs;
  final bool supportsInspect;
  final String logsActionLabel;
  final String workloadNoun;
  final String displayName;

  const RuntimeCapabilities._({
    required this.runtime,
    required this.isDocker,
    required this.isUnikernel,
    required this.isHybrid,
    required this.supportsShell,
    required this.supportsPause,
    required this.supportsCpuAutoscale,
    required this.supportsGpuAutoscale,
    required this.supportsLogs,
    required this.supportsInspect,
    required this.logsActionLabel,
    required this.workloadNoun,
    required this.displayName,
  });

  static String normalize(String? raw) {
    final lower = (raw ?? '').trim().toLowerCase();
    switch (lower) {
      case 'unikernel':
      case 'unikernels':
      case 'unikraft':
      case 'kraft':
      case 'qemu':
      case 'firecracker':
      case 'fc':
      case 'urunc':
      case 'io.containerd.urunc.v2':
        return 'unikernel';
      case 'hybrid':
      case 'mixed':
        return 'hybrid';
      default:
        return 'docker';
    }
  }

  factory RuntimeCapabilities.forRuntime(String? rawRuntime) {
    final norm = normalize(rawRuntime);
    switch (norm) {
      case 'unikernel':
        return const RuntimeCapabilities._(
          runtime: 'unikernel',
          isDocker: false,
          isUnikernel: true,
          isHybrid: false,
          supportsShell: false,
          supportsPause: false,
          supportsCpuAutoscale: true,
          supportsGpuAutoscale: false,
          supportsLogs: true,
          supportsInspect: true,
          logsActionLabel: 'Serial Logs',
          workloadNoun: 'Unikernel',
          displayName: 'Unikernel',
        );
      case 'hybrid':
        return const RuntimeCapabilities._(
          runtime: 'hybrid',
          isDocker: false,
          isUnikernel: false,
          isHybrid: true,
          supportsShell: false,
          supportsPause: false,
          supportsCpuAutoscale: true,
          supportsGpuAutoscale: true,
          supportsLogs: true,
          supportsInspect: true,
          logsActionLabel: 'Logs',
          workloadNoun: 'Hybrid Stack',
          displayName: 'Hybrid (Docker + Unikernel)',
        );
      default:
        return const RuntimeCapabilities._(
          runtime: 'docker',
          isDocker: true,
          isUnikernel: false,
          isHybrid: false,
          supportsShell: true,
          supportsPause: true,
          supportsCpuAutoscale: true,
          supportsGpuAutoscale: true,
          supportsLogs: true,
          supportsInspect: true,
          logsActionLabel: 'Logs',
          workloadNoun: 'Container',
          displayName: 'Docker',
        );
    }
  }

  String unsupportedReason(String action) {
    if (!isUnikernel) return '';
    switch (action.toLowerCase()) {
      case 'shell':
        return 'Not available in Unikernel — unikernels have no OS shell or userspace';
      case 'pause':
      case 'unpause':
      case 'resume':
        return 'Not supported by Unikernel VMM (Kraft/QEMU)';
      case 'gpu':
      case 'gpu_autoscale':
        return 'GPU autoscaling is only available for Docker GPU containers';
      default:
        return 'Not supported for Unikernel workloads';
    }
  }
}
