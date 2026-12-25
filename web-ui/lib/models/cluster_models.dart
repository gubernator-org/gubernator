/// Cluster, Node, Stack, Service, Task, and Deployment models.
library;

import 'auth_security_models.dart';
import '../utils/runtime_capabilities.dart';

class Node {
  final String id;
  final String ip;
  final String role;
  final String status;
  final Map<String, dynamic> labels;
  final String caddyStatus;
  final String caddyfile;
  final String createdAt;
  final String updatedAt;

  final double cpuPercent;
  final int memUsedBytes;
  final int memTotalBytes;
  final double memPercent;
  final int diskUsedBytes;
  final int diskTotalBytes;
  final int diskFreeBytes;
  final double diskPercent;
  final double netBps;

  final bool authMismatch;

  Node({
    required this.id,
    required this.ip,
    required this.role,
    required this.status,
    this.labels = const {},
    this.caddyStatus = '',
    this.caddyfile = '',
    this.authMismatch = false,
    this.createdAt = '',
    this.updatedAt = '',
    this.cpuPercent = 0.0,
    this.memUsedBytes = 0,
    this.memTotalBytes = 0,
    this.memPercent = 0.0,
    this.diskUsedBytes = 0,
    this.diskTotalBytes = 0,
    this.diskFreeBytes = 0,
    this.diskPercent = 0.0,
    this.netBps = 0.0,
  });

  factory Node.fromJson(Map<String, dynamic> json) {
    return Node(
      id: json['id'] ?? '',
      ip: json['ip'] ?? '',
      role: json['role'] ?? '',
      status: json['status'] ?? '',
      labels: json['labels'] ?? {},
      caddyStatus: json['caddy_status'] ?? '',
      caddyfile: json['caddyfile'] ?? '',
      authMismatch: json['auth_mismatch'] == true,
      createdAt: json['created_at'] ?? '',
      updatedAt: json['updated_at'] ?? '',
      cpuPercent: (json['cpu_percent'] as num?)?.toDouble() ?? 0.0,
      memUsedBytes: (json['mem_used_bytes'] as num?)?.toInt() ?? 0,
      memTotalBytes: (json['mem_total_bytes'] as num?)?.toInt() ?? 0,
      memPercent: (json['mem_percent'] as num?)?.toDouble() ?? 0.0,
      diskUsedBytes: (json['disk_used_bytes'] as num?)?.toInt() ?? 0,
      diskTotalBytes: (json['disk_total_bytes'] as num?)?.toInt() ?? 0,
      diskFreeBytes: (json['disk_free_bytes'] as num?)?.toInt() ?? 0,
      diskPercent: (json['disk_percent'] as num?)?.toDouble() ?? 0.0,
      netBps: (json['net_bps'] as num?)?.toDouble() ?? 0.0,
    );
  }

  bool get supportsDocker {
    final val = labels['gbnt.node.runtime.docker']?.toString().toLowerCase();
    return val != 'false';
  }

  bool get supportsUnikernel {
    final val = labels['gbnt.node.runtime.unikernel']?.toString().toLowerCase();
    return val == 'true';
  }

  String get unikernelDriver {
    final val = labels['gbnt.node.unikernel.driver']?.toString();
    return (val != null && val.isNotEmpty) ? val : 'kraft';
  }

  bool get hasKvm {
    final val = labels['gbnt.node.unikernel.kvm']?.toString().toLowerCase();
    return val == 'true';
  }
}

class StackModel {
  final String id;
  final String name;
  final String rawComposeFile;
  final String nodeId;
  final String runtime;
  final int currentRevision;
  final int latestRevision;
  final String activeSlot;
  final String rolloutStatus;
  final String rolloutMessage;
  final String previewHost;
  final String gitComposeRepo;
  final String gitComposeBranch;
  final String gitComposePath;
  final String createdAt;

  StackModel({
    required this.id,
    required this.name,
    this.rawComposeFile = '',
    this.nodeId = '',
    this.runtime = 'docker',
    this.currentRevision = 0,
    this.latestRevision = 0,
    this.activeSlot = '',
    this.rolloutStatus = 'idle',
    this.rolloutMessage = '',
    this.previewHost = '',
    this.gitComposeRepo = '',
    this.gitComposeBranch = '',
    this.gitComposePath = '',
    this.createdAt = '',
  });

  factory StackModel.fromJson(Map<String, dynamic> json) {
    return StackModel(
      id: json['id'] ?? '',
      name: json['name'] ?? '',
      rawComposeFile: json['raw_compose_file'] ?? '',
      nodeId: json['node_id'] ?? '',
      runtime: RuntimeCapabilities.normalize(json['runtime']?.toString()),
      currentRevision: (json['current_revision'] as num?)?.toInt() ?? 0,
      latestRevision: (json['latest_revision'] as num?)?.toInt() ?? 0,
      activeSlot: json['active_slot']?.toString() ?? '',
      rolloutStatus: (json['rollout_status']?.toString().isNotEmpty == true)
          ? json['rollout_status'].toString()
          : 'idle',
      rolloutMessage: json['rollout_message']?.toString() ?? '',
      previewHost: json['preview_host']?.toString() ?? '',
      gitComposeRepo: json['git_compose_repo']?.toString() ?? '',
      gitComposeBranch: json['git_compose_branch']?.toString() ?? '',
      gitComposePath: json['git_compose_path']?.toString() ?? '',
      createdAt: json['created_at'] ?? '',
    );
  }

  bool get canRollback => currentRevision > 1;
  bool get canRollforward => currentRevision > 0 && currentRevision < latestRevision;
  bool get hasGitVolumes => rawComposeFile.contains('gbnt.git.');
  bool get isAwaitingPromotion => rolloutStatus == 'awaiting_promotion';
  bool get isRollingOut =>
      rolloutStatus == 'in_progress' ||
      rolloutStatus == 'verifying' ||
      rolloutStatus == 'switching' ||
      rolloutStatus == 'draining';

  bool get isDocker => runtime == 'docker';
  bool get isUnikernel => runtime == 'unikernel';
  bool get isHybrid => runtime == 'hybrid';

  bool hasAutoscaling(List<Service> services) {
    return services.any((s) => s.stackId == id && s.isAutoscalingEnabled);
  }

  Service? primaryAutoscaleService(List<Service> services) {
    final list = services.where((s) => s.stackId == id && s.isAutoscalingEnabled).toList();
    if (list.isEmpty) return null;
    // Prefer GPU service if any, else first
    return list.firstWhere((s) => s.autoscaleMetric == 'gpu', orElse: () => list.first);
  }
}

class Service {
  final String id;
  final String stackId;
  final String name;
  final String image;
  final String runtime;
  final Map<String, dynamic>? unikernelConfig;
  final int desiredReplicas;
  final List<String> constraints;
  final List<String> ports;
  final String cpuLimit;
  final String memoryLimit;
  final String cpuReservation;
  final String memoryReservation;

  Service({
    required this.id,
    required this.stackId,
    required this.name,
    required this.image,
    this.runtime = 'docker',
    this.unikernelConfig,
    this.desiredReplicas = 1,
    this.constraints = const [],
    this.ports = const [],
    this.cpuLimit = '',
    this.memoryLimit = '',
    this.cpuReservation = '',
    this.memoryReservation = '',
  });

  factory Service.fromJson(Map<String, dynamic> json) {
    return Service(
      id: json['id'] ?? '',
      stackId: json['stack_id'] ?? '',
      name: json['name'] ?? '',
      image: json['image'] ?? '',
      runtime: RuntimeCapabilities.normalize(json['runtime']?.toString()),
      unikernelConfig: json['unikernel_config'] is Map
          ? Map<String, dynamic>.from(json['unikernel_config'] as Map)
          : null,
      desiredReplicas: json['desired_replicas'] ?? 1,
      constraints: (json['constraints'] as List?)?.map((e) => e.toString()).toList() ?? [],
      ports: (json['ports'] as List?)?.map((e) => e.toString()).toList() ?? [],
      cpuLimit: json['cpu_limit'] ?? '',
      memoryLimit: json['memory_limit'] ?? '',
      cpuReservation: json['cpu_reservation'] ?? '',
      memoryReservation: json['memory_reservation'] ?? '',
    );
  }

  bool get isUnikernel => runtime == 'unikernel';
  bool get isDocker => runtime == 'docker';

  bool get isAutoscalingEnabled {
    for (final c in constraints) {
      final lower = c.toLowerCase().trim();
      if (lower == 'gbnt.autoscaling.enable=true' ||
          lower == 'gbnt.autoscaling.enable: true' ||
          lower == 'gbnt.autoscaling.enable=1' ||
          lower == 'gbnt.autoscaling.enable=yes') {
        return true;
      }
    }
    return false;
  }

  String get autoscaleScope {
    // Check single-host affinity overrides first
    for (final c in constraints) {
      final lower = c.toLowerCase().trim();
      if (lower.contains('gbnt.placement.strategy=single-host') ||
          lower.contains('node.hostname ==') ||
          lower.contains('gbnt.node.hostname ==')) {
        return 'host';
      }
    }
    for (final c in constraints) {
      final lower = c.toLowerCase().trim();
      if (lower.startsWith('gbnt.autoscaling.scope=')) {
        final val = lower.split('=').last.trim();
        if (val == 'cluster' || val == 'all' || val == 'multi-host') {
          return 'cluster';
        }
        return 'host';
      }
      if (lower.contains('gbnt.placement.strategy=spread') ||
          lower.contains('gbnt.placement.strategy=multi-host')) {
        return 'cluster';
      }
    }
    return 'host';
  }

  String get autoscaleMetric {
    for (final c in constraints) {
      final lower = c.toLowerCase().trim();
      if (lower.startsWith('gbnt.autoscaling.metric=')) {
        final val = lower.split('=').last.trim();
        if (val.contains('gpu') || val.contains('cuda') || val.contains('nvidia')) {
          return 'gpu';
        }
        return 'cpu';
      }
      if (lower.contains('gpu') || lower.contains('nvidia') || lower.contains('cuda')) {
        return 'gpu';
      }
    }
    return 'cpu';
  }

  double get autoscaleTarget {
    for (final c in constraints) {
      final lower = c.toLowerCase().trim();
      if (lower.startsWith('gbnt.autoscaling.target=')) {
        final val = double.tryParse(lower.split('=').last.trim());
        if (val != null && val > 0) return val;
      }
    }
    return 80.0;
  }

  int get autoscaleMin {
    for (final c in constraints) {
      final lower = c.toLowerCase().trim();
      if (lower.startsWith('gbnt.autoscaling.min=')) {
        final val = int.tryParse(lower.split('=').last.trim());
        if (val != null && val >= 1) return val;
      }
    }
    return 1;
  }

  int get autoscaleMax {
    for (final c in constraints) {
      final lower = c.toLowerCase().trim();
      if (lower.startsWith('gbnt.autoscaling.max=')) {
        final val = int.tryParse(lower.split('=').last.trim());
        if (val != null && val >= 1) return val;
      }
    }
    return 5;
  }

  String get autoscaleCooldown {
    for (final c in constraints) {
      final lower = c.toLowerCase().trim();
      if (lower.startsWith('gbnt.autoscaling.cooldown=')) {
        return lower.split('=').last.trim();
      }
    }
    return '60s';
  }
}

class Task {
  final String id;
  final String serviceId;
  final String nodeId;
  final String runtime;
  final String status;
  final int revision;
  final String slot;
  final String trafficState;
  final String containerName;
  final String containerIp;
  final String cpuLimit;
  final String memoryLimit;
  final String cpuReservation;
  final String memoryReservation;
  final double cpuPercent;
  final int memUsedBytes;
  final String error;
  final String createdAt;

  Task({
    required this.id,
    required this.serviceId,
    required this.nodeId,
    this.runtime = 'docker',
    required this.status,
    this.revision = 0,
    this.slot = '',
    this.trafficState = 'serving',
    this.containerName = '',
    this.containerIp = '',
    this.cpuLimit = '',
    this.memoryLimit = '',
    this.cpuReservation = '',
    this.memoryReservation = '',
    this.cpuPercent = 0.0,
    this.memUsedBytes = 0,
    this.error = '',
    this.createdAt = '',
  });

  factory Task.fromJson(Map<String, dynamic> json) {
    return Task(
      id: json['id'] ?? '',
      serviceId: json['service_id'] ?? '',
      nodeId: json['node_id'] ?? '',
      runtime: RuntimeCapabilities.normalize(json['runtime']?.toString()),
      status: json['status'] ?? '',
      revision: (json['revision'] as num?)?.toInt() ?? 0,
      slot: json['slot']?.toString() ?? '',
      trafficState: (json['traffic_state']?.toString().isNotEmpty == true)
          ? json['traffic_state'].toString()
          : 'serving',
      containerName: json['container_name'] ?? '',
      containerIp: json['container_ip'] ?? '',
      cpuLimit: json['cpu_limit'] ?? '',
      memoryLimit: json['memory_limit'] ?? '',
      cpuReservation: json['cpu_reservation'] ?? '',
      memoryReservation: json['memory_reservation'] ?? '',
      cpuPercent: (json['cpu_percent'] as num?)?.toDouble() ?? 0.0,
      memUsedBytes: (json['mem_used_bytes'] as num?)?.toInt() ?? 0,
      error: json['error'] ?? '',
      createdAt: json['created_at'] ?? '',
    );
  }

  bool get isUnikernel => runtime == 'unikernel';
  bool get isStandby => trafficState == 'standby';
  bool get isPreview => trafficState == 'preview';
}

class GitVolumeSnapshotModel {
  final String service;
  final String repo;
  final String branch;
  final String path;
  final String subpath;
  final String strategy;
  final String commitSha;
  final String commitMsg;
  final String author;
  final String releasePath;
  final String syncedAt;

  GitVolumeSnapshotModel({
    required this.service,
    required this.repo,
    required this.branch,
    required this.path,
    this.subpath = '',
    this.strategy = 'release-dir',
    required this.commitSha,
    this.commitMsg = '',
    this.author = '',
    this.releasePath = '',
    this.syncedAt = '',
  });

  factory GitVolumeSnapshotModel.fromJson(Map<String, dynamic> json) {
    return GitVolumeSnapshotModel(
      service: json['service']?.toString() ?? '',
      repo: json['repo']?.toString() ?? '',
      branch: json['branch']?.toString() ?? 'main',
      path: json['path']?.toString() ?? '',
      subpath: json['subpath']?.toString() ?? '',
      strategy: json['strategy']?.toString() ?? 'release-dir',
      commitSha: json['commit_sha']?.toString() ?? '',
      commitMsg: json['commit_msg']?.toString() ?? '',
      author: json['author']?.toString() ?? '',
      releasePath: json['release_path']?.toString() ?? '',
      syncedAt: json['synced_at']?.toString() ?? '',
    );
  }

  String get shortSha => commitSha.length >= 7 ? commitSha.substring(0, 7) : commitSha;
}

class StackRevisionModel {
  final String id;
  final String stackId;
  final String stackName;
  final int revisionNumber;
  final int parentRevision;
  final String composeRaw;
  final String composeSha256;
  final Map<String, String> imageDigests;
  final List<GitVolumeSnapshotModel> gitSnapshots;
  final String strategy;
  final String slot;
  final String status;
  final String triggerSource;
  final String actor;
  final String changeNote;
  final String createdAt;

  StackRevisionModel({
    required this.id,
    required this.stackId,
    required this.stackName,
    required this.revisionNumber,
    this.parentRevision = 0,
    this.composeRaw = '',
    this.composeSha256 = '',
    this.imageDigests = const {},
    this.gitSnapshots = const [],
    this.strategy = '',
    this.slot = '',
    this.status = 'active',
    this.triggerSource = '',
    this.actor = '',
    this.changeNote = '',
    this.createdAt = '',
  });

  factory StackRevisionModel.fromJson(Map<String, dynamic> json) {
    final imgs = <String, String>{};
    if (json['image_digests'] is Map) {
      (json['image_digests'] as Map).forEach((k, v) {
        imgs[k.toString()] = v?.toString() ?? '';
      });
    }
    final snaps = <GitVolumeSnapshotModel>[];
    if (json['git_snapshots'] is List) {
      for (final item in (json['git_snapshots'] as List)) {
        if (item is Map<String, dynamic>) {
          snaps.add(GitVolumeSnapshotModel.fromJson(item));
        }
      }
    }
    return StackRevisionModel(
      id: json['id']?.toString() ?? '',
      stackId: json['stack_id']?.toString() ?? '',
      stackName: json['stack_name']?.toString() ?? '',
      revisionNumber: (json['revision_number'] as num?)?.toInt() ?? 0,
      parentRevision: (json['parent_revision'] as num?)?.toInt() ?? 0,
      composeRaw: json['compose_raw']?.toString() ?? '',
      composeSha256: json['compose_sha256']?.toString() ?? '',
      imageDigests: imgs,
      gitSnapshots: snaps,
      strategy: json['strategy']?.toString() ?? '',
      slot: json['slot']?.toString() ?? '',
      status: json['status']?.toString() ?? '',
      triggerSource: json['trigger_source']?.toString() ?? '',
      actor: json['actor']?.toString() ?? '',
      changeNote: json['change_note']?.toString() ?? '',
      createdAt: json['created_at']?.toString() ?? '',
    );
  }
}

class GitCredentialModel {
  final String id;
  final String name;
  final String authType;
  final String username;
  final String secretHint;
  final String createdAt;

  GitCredentialModel({
    required this.id,
    required this.name,
    required this.authType,
    this.username = '',
    this.secretHint = '',
    this.createdAt = '',
  });

  factory GitCredentialModel.fromJson(Map<String, dynamic> json) {
    return GitCredentialModel(
      id: json['id']?.toString() ?? '',
      name: json['name']?.toString() ?? '',
      authType: json['auth_type']?.toString() ?? 'https_token',
      username: json['username']?.toString() ?? '',
      secretHint: json['secret_hint']?.toString() ?? '',
      createdAt: json['created_at']?.toString() ?? '',
    );
  }
}

class DnsRecord {
  final String ip;
  final String hostname;

  DnsRecord({
    required this.ip,
    required this.hostname,
  });

  factory DnsRecord.fromJson(Map<String, dynamic> json) {
    return DnsRecord(
      ip: json['ip'] ?? '',
      hostname: json['hostname'] ?? '',
    );
  }
}

class DashboardState {
  final List<Node> nodes;
  final List<StackModel> stacks;
  final List<Service> services;
  final List<Task> tasks;
  final List<DnsRecord> dnsRecords;
  final bool monitorRunning;
  final String caddyStatus;
  final String caddyfile;
  final String version;
  final String clusterDomain;
  final String clusterJoinToken;
  final String activeApiToken;
  final String managerIp;
  final bool updateAvailable;
  final String latestVersion;
  final String releaseNotes;
  final String releaseUrl;
  final ClusterModulesState modules;
  final UserSession? currentUser;

  DashboardState({
    this.nodes = const [],
    this.stacks = const [],
    this.services = const [],
    this.tasks = const [],
    this.dnsRecords = const [],
    this.monitorRunning = false,
    this.caddyStatus = 'not running',
    this.caddyfile = '',
    this.version = 'dev',
    this.clusterDomain = 'gbnt.local',
    this.clusterJoinToken = '',
    this.activeApiToken = '',
    this.managerIp = '',
    this.updateAvailable = false,
    this.latestVersion = '',
    this.releaseNotes = '',
    this.releaseUrl = '',
    this.modules = const ClusterModulesState(),
    this.currentUser,
  });

  factory DashboardState.fromJson(Map<String, dynamic> json) {
    return DashboardState(
      nodes: (json['nodes'] as List? ?? [])
          .map((e) => Node.fromJson(e))
          .toList(),
      stacks: (json['stacks'] as List? ?? [])
          .map((e) => StackModel.fromJson(e))
          .toList(),
      services: (json['services'] as List? ?? [])
          .map((e) => Service.fromJson(e))
          .toList(),
      tasks: (json['tasks'] as List? ?? [])
          .map((e) => Task.fromJson(e))
          .toList(),
      dnsRecords: (json['dns_records'] as List? ?? [])
          .map((e) => DnsRecord.fromJson(e))
          .toList(),
      monitorRunning: json['monitor_running'] ?? false,
      caddyStatus: json['caddy_status'] ?? 'not running',
      caddyfile: json['caddyfile'] ?? '',
      version: json['version'] ?? 'dev',
      clusterDomain: json['cluster_domain'] ?? 'gbnt.local',
      clusterJoinToken: json['cluster_join_token'] ?? '',
      activeApiToken: json['active_api_token'] ?? '',
      managerIp: json['manager_ip'] ?? '',
      updateAvailable: json['update_available'] ?? false,
      latestVersion: json['latest_version'] ?? '',
      releaseNotes: json['release_notes'] ?? '',
      releaseUrl: json['release_url'] ?? '',
      modules: json['modules'] is Map<String, dynamic>
          ? ClusterModulesState.fromJson(json['modules'] as Map<String, dynamic>)
          : const ClusterModulesState(),
      currentUser: json['current_user'] != null ? UserSession.fromJson(json['current_user']) : null,
    );
  }
}

class AdoptionStatsModel {
  final int totalDownloads;
  final Map<String, int> downloadsByOs;
  final int totalReleases;
  final String latestReleaseTag;
  final String latestReleaseDate;
  final int githubStars;
  final int githubForks;
  final int githubWatchers;
  final int githubOpenIssues;
  final List<ReleaseStatsModel> recentReleases;
  final String dataSource;
  final String privacyPolicy;
  final bool telemetryEnabled;
  final String documentationUrl;
  final String checkedAt;

  AdoptionStatsModel({
    this.totalDownloads = 0,
    this.downloadsByOs = const {},
    this.totalReleases = 0,
    this.latestReleaseTag = '',
    this.latestReleaseDate = '',
    this.githubStars = 0,
    this.githubForks = 0,
    this.githubWatchers = 0,
    this.githubOpenIssues = 0,
    this.recentReleases = const [],
    this.dataSource = '',
    this.privacyPolicy = '',
    this.telemetryEnabled = true,
    this.documentationUrl = '',
    this.checkedAt = '',
  });

  factory AdoptionStatsModel.fromJson(Map<String, dynamic> json) {
    Map<String, int> osMap = {};
    if (json['downloads_by_os'] is Map) {
      json['downloads_by_os'].forEach((k, v) {
        osMap[k.toString()] = (v as num?)?.toInt() ?? 0;
      });
    }

    List<ReleaseStatsModel> releases = [];
    if (json['recent_releases'] is List) {
      releases = (json['recent_releases'] as List)
          .map((r) => ReleaseStatsModel.fromJson(r as Map<String, dynamic>))
          .toList();
    }

    return AdoptionStatsModel(
      totalDownloads: (json['total_downloads'] as num?)?.toInt() ?? 0,
      downloadsByOs: osMap,
      totalReleases: (json['total_releases'] as num?)?.toInt() ?? 0,
      latestReleaseTag: json['latest_release_tag'] ?? '',
      latestReleaseDate: json['latest_release_date'] ?? '',
      githubStars: (json['github_stars'] as num?)?.toInt() ?? 0,
      githubForks: (json['github_forks'] as num?)?.toInt() ?? 0,
      githubWatchers: (json['github_watchers'] as num?)?.toInt() ?? 0,
      githubOpenIssues: (json['github_open_issues'] as num?)?.toInt() ?? 0,
      recentReleases: releases,
      dataSource: json['data_source'] ?? '',
      privacyPolicy: json['privacy_policy'] ?? '',
      telemetryEnabled: json['telemetry_enabled'] != false,
      documentationUrl: json['documentation_url'] ?? '',
      checkedAt: json['checked_at'] ?? '',
    );
  }
}

class ReleaseStatsModel {
  final String tagName;
  final String publishedAt;
  final int downloads;
  final String htmlUrl;

  ReleaseStatsModel({
    required this.tagName,
    this.publishedAt = '',
    this.downloads = 0,
    this.htmlUrl = '',
  });

  factory ReleaseStatsModel.fromJson(Map<String, dynamic> json) {
    return ReleaseStatsModel(
      tagName: json['tag_name'] ?? '',
      publishedAt: json['published_at'] ?? '',
      downloads: (json['downloads'] as num?)?.toInt() ?? 0,
      htmlUrl: json['html_url'] ?? '',
    );
  }
}

/// Information and commands for joining a worker node into the cluster
class NodeJoinInfo {
  final String managerIp;
  final String managerHttp;
  final String joinToken;
  final String apiToken;
  final String managerPublicKey;
  final String oneLinerCmd;
  final String dockerCmd;
  final String cliCmd;
  final String cloudInitYaml;

  NodeJoinInfo({
    this.managerIp = '',
    this.managerHttp = '',
    this.joinToken = '',
    this.apiToken = '',
    this.managerPublicKey = '',
    this.oneLinerCmd = '',
    this.dockerCmd = '',
    this.cliCmd = '',
    this.cloudInitYaml = '',
  });

  factory NodeJoinInfo.fromJson(Map<String, dynamic> json) {
    return NodeJoinInfo(
      managerIp: json['manager_ip'] ?? '',
      managerHttp: json['manager_http'] ?? '',
      joinToken: json['join_token'] ?? '',
      apiToken: json['api_token'] ?? '',
      managerPublicKey: json['manager_public_key'] ?? '',
      oneLinerCmd: json['one_liner_cmd'] ?? '',
      dockerCmd: json['docker_cmd'] ?? '',
      cliCmd: json['cli_cmd'] ?? '',
      cloudInitYaml: json['cloud_init_yaml'] ?? '',
    );
  }
}

/// A step log entry generated during SSH node provisioning
class ProvisionStepLog {
  final String step;
  final String message;
  final String status; // "ok", "warn", "error", "running"

  ProvisionStepLog({required this.step, required this.message, required this.status});

  factory ProvisionStepLog.fromJson(Map<String, dynamic> json) {
    return ProvisionStepLog(
      step: json['step'] ?? '',
      message: json['message'] ?? '',
      status: json['status'] ?? 'ok',
    );
  }
}

/// Result returned from remote SSH node provisioning
class NodeProvisionResult {
  final bool success;
  final String message;
  final String? error;
  final List<ProvisionStepLog> logs;
  final Node? node;

  NodeProvisionResult({
    required this.success,
    required this.message,
    this.error,
    this.logs = const [],
    this.node,
  });
}

class ServerStackFileModel {
  final String path;
  final String filename;
  final String directory;
  final int size;
  final String modifiedAt;
  final String inferredName;
  final bool isExample;
  final int services;

  ServerStackFileModel({
    required this.path,
    required this.filename,
    required this.directory,
    required this.size,
    required this.modifiedAt,
    required this.inferredName,
    required this.isExample,
    required this.services,
  });

  factory ServerStackFileModel.fromJson(Map<String, dynamic> json) {
    return ServerStackFileModel(
      path: json['path'] ?? '',
      filename: json['filename'] ?? '',
      directory: json['directory'] ?? '',
      size: (json['size'] as num?)?.toInt() ?? 0,
      modifiedAt: json['modified_at'] ?? '',
      inferredName: json['inferred_name'] ?? '',
      isExample: json['is_example'] == true,
      services: (json['services'] as num?)?.toInt() ?? 0,
    );
  }
}

class POCExampleModel {
  final String id;
  final String name;
  final String category;
  final String description;
  final String filename;
  final String defaultStack;
  final List<String> services;
  final String composeRaw;
  final String icon;
  final List<String> tags;

  POCExampleModel({
    required this.id,
    required this.name,
    required this.category,
    required this.description,
    required this.filename,
    required this.defaultStack,
    required this.services,
    required this.composeRaw,
    required this.icon,
    required this.tags,
  });

  factory POCExampleModel.fromJson(Map<String, dynamic> json) {
    return POCExampleModel(
      id: json['id'] ?? '',
      name: json['name'] ?? '',
      category: json['category'] ?? '',
      description: json['description'] ?? '',
      filename: json['filename'] ?? '',
      defaultStack: json['default_stack'] ?? '',
      services: (json['services'] as List<dynamic>? ?? []).map((s) => s.toString()).toList(),
      composeRaw: json['compose_raw'] ?? '',
      icon: json['icon'] ?? '',
      tags: (json['tags'] as List<dynamic>? ?? []).map((t) => t.toString()).toList(),
    );
  }
}

/// Host port collision metadata returned during stack scheduling conflict
class PortConflictModel {
  final int hostPort;
  final String protocol;
  final String service;
  final String conflictingStack;
  final String conflictingService;
  final String nodeId;
  final String nodeIp;
  final int suggestedPort;

  PortConflictModel({
    required this.hostPort,
    required this.protocol,
    required this.service,
    required this.conflictingStack,
    required this.conflictingService,
    required this.nodeId,
    required this.nodeIp,
    required this.suggestedPort,
  });

  factory PortConflictModel.fromJson(Map<String, dynamic> json) {
    return PortConflictModel(
      hostPort: (json['host_port'] as num?)?.toInt() ?? 0,
      protocol: json['protocol'] ?? 'tcp',
      service: json['service'] ?? '',
      conflictingStack: json['conflicting_stack'] ?? '',
      conflictingService: json['conflicting_service'] ?? '',
      nodeId: json['node_id'] ?? '',
      nodeIp: json['node_ip'] ?? '',
      suggestedPort: (json['suggested_port'] as num?)?.toInt() ?? 0,
    );
  }
}

/// Result of deploying a stack, capturing success, error, or port conflict metadata
class DeployStackResult {
  final bool success;
  final String? error;
  final bool isConflict;
  final List<PortConflictModel> conflicts;
  final String? remappedCompose;
  final String? stackId;
  /// Compose settings the manager accepted but did not apply.
  final List<String> warnings;

  DeployStackResult({
    required this.success,
    this.error,
    this.isConflict = false,
    this.conflicts = const [],
    this.remappedCompose,
    this.stackId,
    this.warnings = const [],
  });
}

/// Optional enterprise cluster modules state (all default to OFF).
class ClusterModulesState {
  final bool secretsEnabled;
  final bool haEnabled;
  final bool haRunning;
  final String haRole;
  final bool vaultRunning;
  final String vaultUrl;
  final String vaultDns;
  final String vaultContainerIp;
  final int secretCount;
  final int nodeCount;
  final bool haEligible;
  final bool haRecommended;

  const ClusterModulesState({
    this.secretsEnabled = false,
    this.haEnabled = false,
    this.haRunning = false,
    this.haRole = 'Stopped',
    this.vaultRunning = false,
    this.vaultUrl = 'https://vault.gbnt.local',
    this.vaultDns = 'vault.gbnt.local:8200',
    this.vaultContainerIp = '',
    this.secretCount = 0,
    this.nodeCount = 0,
    this.haEligible = false,
    this.haRecommended = false,
  });

  factory ClusterModulesState.fromJson(Map<String, dynamic> json) {
    return ClusterModulesState(
      secretsEnabled: json['secrets_enabled'] == true,
      haEnabled: json['ha_enabled'] == true,
      haRunning: json['ha_running'] == true,
      haRole: json['ha_role']?.toString() ?? 'Stopped',
      vaultRunning: json['vault_running'] == true,
      vaultUrl: json['vault_url']?.toString() ?? 'https://vault.gbnt.local',
      vaultDns: json['vault_dns']?.toString() ?? 'vault.gbnt.local:8200',
      vaultContainerIp: json['vault_container_ip']?.toString() ?? '',
      secretCount: (json['secret_count'] as num?)?.toInt() ?? 0,
      nodeCount: (json['node_count'] as num?)?.toInt() ?? 0,
      haEligible: json['ha_eligible'] == true,
      haRecommended: json['ha_recommended'] == true,
    );
  }
}

/// Encrypted secret metadata managed by The Praetorian Guard (never contains plaintext).
class PraetorianSecret {
  final String id;
  final String name;
  final String description;
  final String scope;
  final String valueHint;
  final int version;
  final bool syncedToBao;
  final String createdBy;
  final String updatedAt;

  const PraetorianSecret({
    required this.id,
    required this.name,
    this.description = '',
    this.scope = 'global',
    this.valueHint = '****',
    this.version = 1,
    this.syncedToBao = false,
    this.createdBy = '',
    this.updatedAt = '',
  });

  factory PraetorianSecret.fromJson(Map<String, dynamic> json) {
    return PraetorianSecret(
      id: json['id']?.toString() ?? '',
      name: json['name']?.toString() ?? '',
      description: json['description']?.toString() ?? '',
      scope: json['scope']?.toString() ?? 'global',
      valueHint: json['value_hint']?.toString() ?? '****',
      version: (json['version'] as num?)?.toInt() ?? 1,
      syncedToBao: json['synced_to_bao'] == true,
      createdBy: json['created_by']?.toString() ?? '',
      updatedAt: json['updated_at']?.toString() ?? '',
    );
  }
}

/// Scoped OpenBao access token metadata managed under vault-secrets.
class VaultAccessTokenModel {
  final String id;
  final String name;
  final String scope;
  final String policy;
  final String tokenHint;
  final String ttl;
  final String? expiresAt;
  final String createdBy;
  final String createdAt;

  const VaultAccessTokenModel({
    required this.id,
    required this.name,
    this.scope = 'global',
    this.policy = 'read-only',
    this.tokenHint = '****',
    this.ttl = '',
    this.expiresAt,
    this.createdBy = '',
    this.createdAt = '',
  });

  factory VaultAccessTokenModel.fromJson(Map<String, dynamic> json) {
    return VaultAccessTokenModel(
      id: json['id']?.toString() ?? '',
      name: json['name']?.toString() ?? '',
      scope: json['scope']?.toString() ?? 'global',
      policy: json['policy']?.toString() ?? 'read-only',
      tokenHint: json['token_hint']?.toString() ?? '****',
      ttl: json['ttl']?.toString() ?? '',
      expiresAt: json['expires_at']?.toString(),
      createdBy: json['created_by']?.toString() ?? '',
      createdAt: json['created_at']?.toString() ?? '',
    );
  }
}

/// Voting/non-voting Raft peer inside The Senate (HA).
class HAPeerModel {
  final String id;
  final String address;
  final String suffrage;
  final bool isLeader;

  const HAPeerModel({
    required this.id,
    required this.address,
    this.suffrage = 'Voter',
    this.isLeader = false,
  });

  factory HAPeerModel.fromJson(Map<String, dynamic> json) {
    return HAPeerModel(
      id: json['id']?.toString() ?? '',
      address: json['address']?.toString() ?? '',
      suffrage: json['suffrage']?.toString() ?? 'Voter',
      isLeader: json['is_leader'] == true,
    );
  }
}

/// Live Raft quorum and replication status of The Senate (HA).
class HAStatusModel {
  final bool enabled;
  final bool running;
  final String nodeId;
  final String role;
  final String leaderId;
  final String leaderAddr;
  final String bindAddr;
  final String advertiseAddr;
  final int term;
  final int commitIndex;
  final int appliedIndex;
  final int appliedCount;
  final List<HAPeerModel> peers;
  final int activeHosts;
  final bool haEligible;
  final bool haRecommended;
  final bool quorumHealthy;
  final String warning;

  const HAStatusModel({
    this.enabled = false,
    this.running = false,
    this.nodeId = '',
    this.role = 'Stopped',
    this.leaderId = '',
    this.leaderAddr = '',
    this.bindAddr = '',
    this.advertiseAddr = '',
    this.term = 0,
    this.commitIndex = 0,
    this.appliedIndex = 0,
    this.appliedCount = 0,
    this.peers = const [],
    this.activeHosts = 0,
    this.haEligible = false,
    this.haRecommended = false,
    this.quorumHealthy = false,
    this.warning = '',
  });

  factory HAStatusModel.fromJson(Map<String, dynamic> json) {
    final peerList = (json['peers'] as List? ?? [])
        .whereType<Map<String, dynamic>>()
        .map(HAPeerModel.fromJson)
        .toList();
    return HAStatusModel(
      enabled: json['enabled'] == true,
      running: json['running'] == true,
      nodeId: json['node_id']?.toString() ?? '',
      role: json['role']?.toString() ?? 'Stopped',
      leaderId: json['leader_id']?.toString() ?? '',
      leaderAddr: json['leader_addr']?.toString() ?? '',
      bindAddr: json['bind_addr']?.toString() ?? '',
      advertiseAddr: json['advertise_addr']?.toString() ?? '',
      term: (json['term'] as num?)?.toInt() ?? 0,
      commitIndex: (json['commit_index'] as num?)?.toInt() ?? 0,
      appliedIndex: (json['applied_index'] as num?)?.toInt() ?? 0,
      appliedCount: (json['applied_count'] as num?)?.toInt() ?? 0,
      peers: peerList,
      activeHosts: (json['active_hosts'] as num?)?.toInt() ?? 0,
      haEligible: json['ha_eligible'] == true,
      haRecommended: json['ha_recommended'] == true,
      quorumHealthy: json['quorum_healthy'] == true,
      warning: json['warning']?.toString() ?? '',
    );
  }
}
