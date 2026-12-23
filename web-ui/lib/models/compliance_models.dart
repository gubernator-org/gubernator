/// Regulatory & Security Compliance models (ENS, NIS2, CIS Docker, ISO 27001, DORA).
library;

// ---------------------------------------------------------------------------
// ESQUEMA NACIONAL DE SEGURIDAD (ENS RD 311/2022) MODELS
// ---------------------------------------------------------------------------

class ENSMeasureModel {
  final String id;
  final String name;
  final String area;
  final String dimension;
  final List<String> applicableLevels;
  final String status; // COMPLIANT, PARTIAL, NON_COMPLIANT
  final double score;
  final String evidence;
  final String recommendation;
  final double weight;

  ENSMeasureModel({
    required this.id,
    required this.name,
    required this.area,
    required this.dimension,
    required this.applicableLevels,
    required this.status,
    required this.score,
    required this.evidence,
    required this.recommendation,
    required this.weight,
  });

  bool get isCompliant => status == 'COMPLIANT';
  bool get isPartial => status == 'PARTIAL';
  bool get isNonCompliant => status == 'NON_COMPLIANT';

  factory ENSMeasureModel.fromJson(Map<String, dynamic> json) {
    final levels = <String>[];
    if (json['applicable_levels'] != null && json['applicable_levels'] is List) {
      for (final l in json['applicable_levels']) {
        levels.add(l.toString());
      }
    }
    return ENSMeasureModel(
      id: json['id'] ?? '',
      name: json['name'] ?? '',
      area: json['area'] ?? '',
      dimension: json['dimension'] ?? '',
      applicableLevels: levels,
      status: json['status'] ?? 'NON_COMPLIANT',
      score: (json['score'] as num?)?.toDouble() ?? 0.0,
      evidence: json['evidence'] ?? '',
      recommendation: json['recommendation'] ?? '',
      weight: (json['weight'] as num?)?.toDouble() ?? 1.0,
    );
  }
}

class ENSSummaryModel {
  final String evaluatedAt;
  final String clusterStatus;
  final double basicoScore;
  final double medioScore;
  final double altoScore;
  final String overallCategory; // BASICO, MEDIO, ALTO, INSUFICIENTE
  final int compliantCount;
  final int partialCount;
  final int nonCompliantCount;
  final int totalMeasures;
  final List<ENSMeasureModel> measures;

  ENSSummaryModel({
    required this.evaluatedAt,
    required this.clusterStatus,
    required this.basicoScore,
    required this.medioScore,
    required this.altoScore,
    required this.overallCategory,
    required this.compliantCount,
    required this.partialCount,
    required this.nonCompliantCount,
    required this.totalMeasures,
    required this.measures,
  });

  factory ENSSummaryModel.fromJson(Map<String, dynamic> json) {
    final mList = <ENSMeasureModel>[];
    if (json['measures'] != null && json['measures'] is List) {
      for (final m in json['measures']) {
        if (m is Map<String, dynamic>) {
          mList.add(ENSMeasureModel.fromJson(m));
        }
      }
    }
    return ENSSummaryModel(
      evaluatedAt: json['evaluated_at'] ?? '',
      clusterStatus: json['cluster_status'] ?? 'ACTIVE',
      basicoScore: (json['basico_score'] as num?)?.toDouble() ?? 0.0,
      medioScore: (json['medio_score'] as num?)?.toDouble() ?? 0.0,
      altoScore: (json['alto_score'] as num?)?.toDouble() ?? 0.0,
      overallCategory: json['overall_category'] ?? 'INSUFICIENTE',
      compliantCount: (json['compliant_count'] as num?)?.toInt() ?? 0,
      partialCount: (json['partial_count'] as num?)?.toInt() ?? 0,
      nonCompliantCount: (json['non_compliant_count'] as num?)?.toInt() ?? 0,
      totalMeasures: (json['total_measures'] as num?)?.toInt() ?? 0,
      measures: mList,
    );
  }
}

// -----------------------------------------------------------------------------
// NIS 2 Directive (EU 2022/2555) Compliance Models
// -----------------------------------------------------------------------------

class NIS2MeasureModel {
  final String id;
  final String article;
  final String name;
  final String domain;
  final List<String> applicableEntities;
  final String status; // COMPLIANT, PARTIAL, NON_COMPLIANT
  final double score;
  final double weight;
  final String evidence;
  final String remediation;

  NIS2MeasureModel({
    required this.id,
    required this.article,
    required this.name,
    required this.domain,
    required this.applicableEntities,
    required this.status,
    required this.score,
    required this.weight,
    required this.evidence,
    required this.remediation,
  });

  bool get isCompliant => status == 'COMPLIANT';
  bool get isPartial => status == 'PARTIAL';
  bool get isNonCompliant => status == 'NON_COMPLIANT';

  factory NIS2MeasureModel.fromJson(Map<String, dynamic> json) {
    final entities = <String>[];
    if (json['applicable_entities'] != null && json['applicable_entities'] is List) {
      for (final e in json['applicable_entities']) {
        entities.add(e.toString());
      }
    }
    return NIS2MeasureModel(
      id: json['id'] ?? '',
      article: json['article'] ?? '',
      name: json['name'] ?? '',
      domain: json['domain'] ?? '',
      applicableEntities: entities,
      status: json['status'] ?? 'NON_COMPLIANT',
      score: (json['score'] as num?)?.toDouble() ?? 0.0,
      weight: (json['weight'] as num?)?.toDouble() ?? 1.0,
      evidence: json['evidence'] ?? '',
      remediation: json['remediation'] ?? '',
    );
  }
}

class NIS2SummaryModel {
  final String evaluatedAt;
  final String clusterStatus;
  final double essentialScore;
  final double importantScore;
  final String overallReadiness; // HIGH, MEDIUM, BASIC, INSUFFICIENT
  final int compliantCount;
  final int partialCount;
  final int nonCompliantCount;
  final int totalMeasures;
  final List<NIS2MeasureModel> measures;

  NIS2SummaryModel({
    required this.evaluatedAt,
    required this.clusterStatus,
    required this.essentialScore,
    required this.importantScore,
    required this.overallReadiness,
    required this.compliantCount,
    required this.partialCount,
    required this.nonCompliantCount,
    required this.totalMeasures,
    required this.measures,
  });

  factory NIS2SummaryModel.fromJson(Map<String, dynamic> json) {
    final mList = <NIS2MeasureModel>[];
    if (json['measures'] != null && json['measures'] is List) {
      for (final m in json['measures']) {
        if (m is Map<String, dynamic>) {
          mList.add(NIS2MeasureModel.fromJson(m));
        }
      }
    }
    return NIS2SummaryModel(
      evaluatedAt: json['evaluated_at'] ?? '',
      clusterStatus: json['cluster_status'] ?? 'ACTIVE',
      essentialScore: (json['essential_score'] as num?)?.toDouble() ?? 0.0,
      importantScore: (json['important_score'] as num?)?.toDouble() ?? 0.0,
      overallReadiness: json['overall_readiness'] ?? 'INSUFFICIENT',
      compliantCount: (json['compliant_count'] as num?)?.toInt() ?? 0,
      partialCount: (json['partial_count'] as num?)?.toInt() ?? 0,
      nonCompliantCount: (json['non_compliant_count'] as num?)?.toInt() ?? 0,
      totalMeasures: (json['total_measures'] as num?)?.toInt() ?? 0,
      measures: mList,
    );
  }
}

// -----------------------------------------------------------------------------
// CIS Docker Benchmark v1.6.0 Compliance Models
// -----------------------------------------------------------------------------

class CISDockerCheckModel {
  final String id;
  final String section;
  final String title;
  final String level; // "Level 1" or "Level 2"
  final bool scored;
  final String status; // "PASS", "WARN", "FAIL", "INFO"
  final String evidence;
  final String remediation;
  final String audit;

  CISDockerCheckModel({
    required this.id,
    required this.section,
    required this.title,
    required this.level,
    required this.scored,
    required this.status,
    required this.evidence,
    required this.remediation,
    required this.audit,
  });

  bool get isPass => status == 'PASS';
  bool get isWarn => status == 'WARN';
  bool get isFail => status == 'FAIL';
  bool get isInfo => status == 'INFO';
  bool get isLevel1 => level == 'Level 1';
  bool get isLevel2 => level == 'Level 2';

  factory CISDockerCheckModel.fromJson(Map<String, dynamic> json) {
    return CISDockerCheckModel(
      id: json['id'] ?? '',
      section: json['section'] ?? '',
      title: json['title'] ?? '',
      level: json['level'] ?? 'Level 1',
      scored: json['scored'] ?? true,
      status: json['status'] ?? 'FAIL',
      evidence: json['evidence'] ?? '',
      remediation: json['remediation'] ?? '',
      audit: json['audit'] ?? '',
    );
  }
}

class CISDockerSummaryModel {
  final String evaluatedAt;
  final String benchmarkVersion;
  final int totalChecks;
  final int passCount;
  final int warnCount;
  final int failCount;
  final int infoCount;
  final double scorePercent;
  final double level1Score;
  final double level2Score;
  final String postureGrade;
  final List<CISDockerCheckModel> checks;

  CISDockerSummaryModel({
    required this.evaluatedAt,
    required this.benchmarkVersion,
    required this.totalChecks,
    required this.passCount,
    required this.warnCount,
    required this.failCount,
    required this.infoCount,
    required this.scorePercent,
    required this.level1Score,
    required this.level2Score,
    required this.postureGrade,
    required this.checks,
  });

  factory CISDockerSummaryModel.fromJson(Map<String, dynamic> json) {
    final cList = <CISDockerCheckModel>[];
    if (json['checks'] != null && json['checks'] is List) {
      for (final c in json['checks']) {
        if (c is Map<String, dynamic>) {
          cList.add(CISDockerCheckModel.fromJson(c));
        }
      }
    }
    return CISDockerSummaryModel(
      evaluatedAt: json['evaluated_at'] ?? '',
      benchmarkVersion: json['benchmark_version'] ?? 'v1.6.0',
      totalChecks: (json['total_checks'] as num?)?.toInt() ?? 0,
      passCount: (json['pass_count'] as num?)?.toInt() ?? 0,
      warnCount: (json['warn_count'] as num?)?.toInt() ?? 0,
      failCount: (json['fail_count'] as num?)?.toInt() ?? 0,
      infoCount: (json['info_count'] as num?)?.toInt() ?? 0,
      scorePercent: (json['score_percent'] as num?)?.toDouble() ?? 0.0,
      level1Score: (json['level1_score'] as num?)?.toDouble() ?? 0.0,
      level2Score: (json['level2_score'] as num?)?.toDouble() ?? 0.0,
      postureGrade: json['posture_grade'] ?? 'B',
      checks: cList,
    );
  }
}

// -----------------------------------------------------------------------------
// ISO/IEC 27001:2022 ANNEX A COMPLIANCE MODELS
// -----------------------------------------------------------------------------

class ISO27001ControlModel {
  final String id;
  final String theme; // "A.5 Organizational" or "A.8 Technological"
  final String title;
  final String description;
  final String status; // "COMPLIANT", "PARTIAL", "NON_COMPLIANT"
  final double score;
  final double weight;
  final String evidence;
  final String remediation;
  final String audit;

  ISO27001ControlModel({
    required this.id,
    required this.theme,
    required this.title,
    required this.description,
    required this.status,
    required this.score,
    required this.weight,
    required this.evidence,
    required this.remediation,
    required this.audit,
  });

  bool get isCompliant => status == 'COMPLIANT';
  bool get isPartial => status == 'PARTIAL';
  bool get isNonCompliant => status == 'NON_COMPLIANT';
  bool get isThemeA5 => theme.contains('A.5');
  bool get isThemeA8 => theme.contains('A.8');

  factory ISO27001ControlModel.fromJson(Map<String, dynamic> json) {
    return ISO27001ControlModel(
      id: json['id'] ?? '',
      theme: json['theme'] ?? 'A.8 Technological',
      title: json['title'] ?? '',
      description: json['description'] ?? '',
      status: json['status'] ?? 'NON_COMPLIANT',
      score: (json['score'] as num?)?.toDouble() ?? 0.0,
      weight: (json['weight'] as num?)?.toDouble() ?? 1.0,
      evidence: json['evidence'] ?? '',
      remediation: json['remediation'] ?? '',
      audit: json['audit'] ?? '',
    );
  }
}

class ISO27001SummaryModel {
  final String evaluatedAt;
  final String standardVersion;
  final int totalControls;
  final int compliantCount;
  final int partialCount;
  final int nonCompliantCount;
  final double overallScore;
  final double themeA5Score;
  final double themeA8Score;
  final String postureGrade;
  final String statementOfApplicability;
  final List<ISO27001ControlModel> controls;

  ISO27001SummaryModel({
    required this.evaluatedAt,
    required this.standardVersion,
    required this.totalControls,
    required this.compliantCount,
    required this.partialCount,
    required this.nonCompliantCount,
    required this.overallScore,
    required this.themeA5Score,
    required this.themeA8Score,
    required this.postureGrade,
    required this.statementOfApplicability,
    required this.controls,
  });

  factory ISO27001SummaryModel.fromJson(Map<String, dynamic> json) {
    final cList = <ISO27001ControlModel>[];
    if (json['controls'] != null && json['controls'] is List) {
      for (final c in json['controls']) {
        if (c is Map<String, dynamic>) {
          cList.add(ISO27001ControlModel.fromJson(c));
        }
      }
    }
    return ISO27001SummaryModel(
      evaluatedAt: json['evaluated_at'] ?? '',
      standardVersion: json['standard_version'] ?? 'ISO/IEC 27001:2022',
      totalControls: (json['total_controls'] as num?)?.toInt() ?? 0,
      compliantCount: (json['compliant_count'] as num?)?.toInt() ?? 0,
      partialCount: (json['partial_count'] as num?)?.toInt() ?? 0,
      nonCompliantCount: (json['non_compliant_count'] as num?)?.toInt() ?? 0,
      overallScore: (json['overall_score'] as num?)?.toDouble() ?? 0.0,
      themeA5Score: (json['theme_a5_score'] as num?)?.toDouble() ?? 0.0,
      themeA8Score: (json['theme_a8_score'] as num?)?.toDouble() ?? 0.0,
      postureGrade: json['posture_grade'] ?? 'B',
      statementOfApplicability: json['statement_of_applicability'] ?? '',
      controls: cList,
    );
  }
}

// -----------------------------------------------------------------------------
// DORA (Regulation EU 2022/2554) Compliance Models
// -----------------------------------------------------------------------------

class DORAMeasureModel {
  final String id;
  final String pillar;
  final String article;
  final String title;
  final String description;
  final String status; // COMPLIANT, PARTIAL, NON_COMPLIANT
  final double score;
  final double weight;
  final String evidence;
  final String remediation;

  DORAMeasureModel({
    required this.id,
    required this.pillar,
    required this.article,
    required this.title,
    required this.description,
    required this.status,
    required this.score,
    required this.weight,
    required this.evidence,
    required this.remediation,
  });

  bool get isCompliant => status == 'COMPLIANT';
  bool get isPartial => status == 'PARTIAL';
  bool get isNonCompliant => status == 'NON_COMPLIANT';

  factory DORAMeasureModel.fromJson(Map<String, dynamic> json) {
    return DORAMeasureModel(
      id: json['id'] ?? '',
      pillar: json['pillar'] ?? '',
      article: json['article'] ?? '',
      title: json['title'] ?? '',
      description: json['description'] ?? '',
      status: json['status'] ?? 'NON_COMPLIANT',
      score: (json['score'] as num?)?.toDouble() ?? 0.0,
      weight: (json['weight'] as num?)?.toDouble() ?? 1.0,
      evidence: json['evidence'] ?? '',
      remediation: json['remediation'] ?? '',
    );
  }
}

class DORASummaryModel {
  final String evaluatedAt;
  final String standardVersion;
  final double overallScore;
  final String overallReadiness; // HIGH, MEDIUM, BASIC, INSUFFICIENT
  final double pillar1Score;
  final double pillar2Score;
  final double pillar3Score;
  final double pillar4Score;
  final double pillar5Score;
  final int compliantCount;
  final int partialCount;
  final int nonCompliantCount;
  final int totalMeasures;
  final List<DORAMeasureModel> measures;

  DORASummaryModel({
    required this.evaluatedAt,
    required this.standardVersion,
    required this.overallScore,
    required this.overallReadiness,
    required this.pillar1Score,
    required this.pillar2Score,
    required this.pillar3Score,
    required this.pillar4Score,
    required this.pillar5Score,
    required this.compliantCount,
    required this.partialCount,
    required this.nonCompliantCount,
    required this.totalMeasures,
    required this.measures,
  });

  factory DORASummaryModel.fromJson(Map<String, dynamic> json) {
    final mList = <DORAMeasureModel>[];
    if (json['measures'] != null && json['measures'] is List) {
      for (final m in json['measures']) {
        if (m is Map<String, dynamic>) {
          mList.add(DORAMeasureModel.fromJson(m));
        }
      }
    }
    return DORASummaryModel(
      evaluatedAt: json['evaluated_at'] ?? '',
      standardVersion: json['standard_version'] ?? 'Regulation (EU) 2022/2554 (DORA)',
      overallScore: (json['overall_score'] as num?)?.toDouble() ?? 0.0,
      overallReadiness: json['overall_readiness'] ?? 'INSUFFICIENT',
      pillar1Score: (json['pillar1_score'] as num?)?.toDouble() ?? 0.0,
      pillar2Score: (json['pillar2_score'] as num?)?.toDouble() ?? 0.0,
      pillar3Score: (json['pillar3_score'] as num?)?.toDouble() ?? 0.0,
      pillar4Score: (json['pillar4_score'] as num?)?.toDouble() ?? 0.0,
      pillar5Score: (json['pillar5_score'] as num?)?.toDouble() ?? 0.0,
      compliantCount: (json['compliant_count'] as num?)?.toInt() ?? 0,
      partialCount: (json['partial_count'] as num?)?.toInt() ?? 0,
      nonCompliantCount: (json['non_compliant_count'] as num?)?.toInt() ?? 0,
      totalMeasures: (json['total_measures'] as num?)?.toInt() ?? 0,
      measures: mList,
    );
  }
}

// -----------------------------------------------------------------------------
// Unified Continuous Compliance & Regulatory Suite Models
// -----------------------------------------------------------------------------

class StandardScoreModel {
  final String name;
  final String code; // "ENS", "NIS2", "CIS", "ISO27001"
  final double score;
  final String status;
  final String category;
  final int compliantCount;
  final int totalMeasures;
  final String evaluatedAt;

  StandardScoreModel({
    required this.name,
    required this.code,
    required this.score,
    required this.status,
    required this.category,
    required this.compliantCount,
    required this.totalMeasures,
    required this.evaluatedAt,
  });

  factory StandardScoreModel.fromJson(Map<String, dynamic> json) {
    return StandardScoreModel(
      name: json['name'] ?? '',
      code: json['code'] ?? '',
      score: (json['score'] as num?)?.toDouble() ?? 0.0,
      status: json['status'] ?? 'NON_COMPLIANT',
      category: json['category'] ?? '',
      compliantCount: (json['compliant_count'] as num?)?.toInt() ?? 0,
      totalMeasures: (json['total_measures'] as num?)?.toInt() ?? 0,
      evaluatedAt: json['evaluated_at'] ?? '',
    );
  }
}

class ComplianceOverviewModel {
  final String evaluatedAt;
  final String triggerSource;
  final double overallScore;
  final String overallStatus;
  final List<StandardScoreModel> standards;
  final List<String> degradedStandards;

  ComplianceOverviewModel({
    required this.evaluatedAt,
    required this.triggerSource,
    required this.overallScore,
    required this.overallStatus,
    required this.standards,
    required this.degradedStandards,
  });

  factory ComplianceOverviewModel.fromJson(Map<String, dynamic> json) {
    final stds = <StandardScoreModel>[];
    if (json['standards'] != null && json['standards'] is List) {
      for (final item in json['standards']) {
        if (item is Map<String, dynamic>) {
          stds.add(StandardScoreModel.fromJson(item));
        }
      }
    }
    final degraded = <String>[];
    if (json['degraded_standards'] != null && json['degraded_standards'] is List) {
      for (final d in json['degraded_standards']) {
        degraded.add(d.toString());
      }
    }
    return ComplianceOverviewModel(
      evaluatedAt: json['evaluated_at'] ?? '',
      triggerSource: json['trigger_source'] ?? '',
      overallScore: (json['overall_score'] as num?)?.toDouble() ?? 0.0,
      overallStatus: json['overall_status'] ?? 'ACTION_REQUIRED',
      standards: stds,
      degradedStandards: degraded,
    );
  }

  StandardScoreModel? getStandard(String code) {
    for (final s in standards) {
      if (s.code.toUpperCase() == code.toUpperCase()) return s;
    }
    return null;
  }
}

class OWASPControlModel {
  final String id;
  final String domain;
  final String reference;
  final String title;
  final String description;
  final String status;
  final double score;
  final String severity;
  final String evidence;
  final String remediation;
  final bool autoFixable;
  final String autoFixLabel;

  OWASPControlModel({
    required this.id,
    required this.domain,
    required this.reference,
    required this.title,
    required this.description,
    required this.status,
    required this.score,
    required this.severity,
    required this.evidence,
    required this.remediation,
    this.autoFixable = false,
    this.autoFixLabel = '',
  });

  factory OWASPControlModel.fromJson(Map<String, dynamic> json) {
    return OWASPControlModel(
      id: json['id'] ?? '',
      domain: json['domain'] ?? 'TOP10_WEB',
      reference: json['reference'] ?? '',
      title: json['title'] ?? '',
      description: json['description'] ?? '',
      status: json['status'] ?? 'NON_COMPLIANT',
      score: (json['score'] as num?)?.toDouble() ?? 0.0,
      severity: json['severity'] ?? 'MEDIUM',
      evidence: json['evidence'] ?? '',
      remediation: json['remediation'] ?? '',
      autoFixable: json['auto_fixable'] == true,
      autoFixLabel: json['auto_fix_label'] ?? '',
    );
  }
}

class OWASPSummaryModel {
  final String evaluatedAt;
  final String standardVersion;
  final double overallScore;
  final String grade;
  final double top10WebScore;
  final double apiTop10Score;
  final double asvsScore;
  final double dockerTop10Score;
  final double llmTop10Score;
  final int compliantCount;
  final int partialCount;
  final int nonCompliantCount;
  final int totalControls;
  final List<String> exposedAiPorts;
  final List<OWASPControlModel> controls;

  OWASPSummaryModel({
    required this.evaluatedAt,
    required this.standardVersion,
    required this.overallScore,
    required this.grade,
    required this.top10WebScore,
    required this.apiTop10Score,
    required this.asvsScore,
    required this.dockerTop10Score,
    required this.llmTop10Score,
    required this.compliantCount,
    required this.partialCount,
    required this.nonCompliantCount,
    required this.totalControls,
    this.exposedAiPorts = const [],
    this.controls = const [],
  });

  factory OWASPSummaryModel.fromJson(Map<String, dynamic> json) {
    final ctrls = <OWASPControlModel>[];
    if (json['controls'] is List) {
      for (final c in json['controls']) {
        if (c is Map<String, dynamic>) ctrls.add(OWASPControlModel.fromJson(c));
      }
    }
    return OWASPSummaryModel(
      evaluatedAt: json['evaluated_at'] ?? '',
      standardVersion: json['standard_version'] ?? 'OWASP Security Suite',
      overallScore: (json['overall_score'] as num?)?.toDouble() ?? 0.0,
      grade: json['grade'] ?? 'C',
      top10WebScore: (json['top10_web_score'] as num?)?.toDouble() ?? 0.0,
      apiTop10Score: (json['api_top10_score'] as num?)?.toDouble() ?? 0.0,
      asvsScore: (json['asvs_score'] as num?)?.toDouble() ?? 0.0,
      dockerTop10Score: (json['docker_top10_score'] as num?)?.toDouble() ?? 0.0,
      llmTop10Score: (json['llm_top10_score'] as num?)?.toDouble() ?? 0.0,
      compliantCount: (json['compliant_count'] as num?)?.toInt() ?? 0,
      partialCount: (json['partial_count'] as num?)?.toInt() ?? 0,
      nonCompliantCount: (json['non_compliant_count'] as num?)?.toInt() ?? 0,
      totalControls: (json['total_controls'] as num?)?.toInt() ?? 0,
      exposedAiPorts: (json['exposed_ai_ports'] as List?)?.map((e) => e.toString()).toList() ?? const [],
      controls: ctrls,
    );
  }
}

class OWASPDASTFindingModel {
  final String wstgCode;
  final String owaspRef;
  final String severity;
  final String status;
  final String title;
  final String evidence;
  final String remediation;
  final bool autoFixable;
  final String remediateControlId;
  final String autoFixLabel;

  OWASPDASTFindingModel({
    required this.wstgCode,
    required this.owaspRef,
    required this.severity,
    required this.status,
    required this.title,
    required this.evidence,
    required this.remediation,
    this.autoFixable = false,
    this.remediateControlId = '',
    this.autoFixLabel = '',
  });

  factory OWASPDASTFindingModel.fromJson(Map<String, dynamic> json) {
    return OWASPDASTFindingModel(
      wstgCode: json['wstg_code'] ?? '',
      owaspRef: json['owasp_ref'] ?? '',
      severity: json['severity'] ?? 'MEDIUM',
      status: json['status'] ?? 'WARN',
      title: json['title'] ?? '',
      evidence: json['evidence'] ?? '',
      remediation: json['remediation'] ?? '',
      autoFixable: json['auto_fixable'] == true,
      remediateControlId: json['remediate_control_id'] ?? '',
      autoFixLabel: json['auto_fix_label'] ?? '',
    );
  }
}

class OWASPDASTResultModel {
  final String id;
  final String targetUrl;
  final String scannedAt;
  final int durationMs;
  final String scannerEngine;
  final int httpStatus;
  final String tlsVersion;
  final double score;
  final String grade;
  final int passedChecks;
  final int failedChecks;
  final int warningChecks;
  final int wafBlockedCount;
  final int wafProbesRun;
  final List<OWASPDASTFindingModel> findings;
  final String zapOutput;
  final String error;

  OWASPDASTResultModel({
    required this.id,
    required this.targetUrl,
    required this.scannedAt,
    this.durationMs = 0,
    this.scannerEngine = 'gubernator-wstg-native',
    this.httpStatus = 0,
    this.tlsVersion = '',
    this.score = 0.0,
    this.grade = 'F',
    this.passedChecks = 0,
    this.failedChecks = 0,
    this.warningChecks = 0,
    this.wafBlockedCount = 0,
    this.wafProbesRun = 0,
    this.findings = const [],
    this.zapOutput = '',
    this.error = '',
  });

  factory OWASPDASTResultModel.fromJson(Map<String, dynamic> json) {
    final flist = <OWASPDASTFindingModel>[];
    if (json['findings'] is List) {
      for (final f in json['findings']) {
        if (f is Map<String, dynamic>) flist.add(OWASPDASTFindingModel.fromJson(f));
      }
    }
    return OWASPDASTResultModel(
      id: json['id'] ?? '',
      targetUrl: json['target_url'] ?? '',
      scannedAt: json['scanned_at'] ?? '',
      durationMs: (json['duration_ms'] as num?)?.toInt() ?? 0,
      scannerEngine: json['scanner_engine'] ?? 'gubernator-wstg-native',
      httpStatus: (json['http_status'] as num?)?.toInt() ?? 0,
      tlsVersion: json['tls_version'] ?? '',
      score: (json['score'] as num?)?.toDouble() ?? 0.0,
      grade: json['grade'] ?? 'F',
      passedChecks: (json['passed_checks'] as num?)?.toInt() ?? 0,
      failedChecks: (json['failed_checks'] as num?)?.toInt() ?? 0,
      warningChecks: (json['warning_checks'] as num?)?.toInt() ?? 0,
      wafBlockedCount: (json['waf_blocked_count'] as num?)?.toInt() ?? 0,
      wafProbesRun: (json['waf_probes_run'] as num?)?.toInt() ?? 0,
      findings: flist,
      zapOutput: json['zap_output'] ?? '',
      error: json['error'] ?? '',
    );
  }
}

class OWASPComposeFindingModel {
  final String ruleId;
  final String owaspRef;
  final String service;
  final String severity;
  final String title;
  final String detail;
  final String remediation;

  OWASPComposeFindingModel({
    required this.ruleId,
    required this.owaspRef,
    required this.service,
    required this.severity,
    required this.title,
    required this.detail,
    required this.remediation,
  });

  factory OWASPComposeFindingModel.fromJson(Map<String, dynamic> json) {
    return OWASPComposeFindingModel(
      ruleId: json['rule_id'] ?? '',
      owaspRef: json['owasp_ref'] ?? '',
      service: json['service'] ?? '',
      severity: json['severity'] ?? 'MEDIUM',
      title: json['title'] ?? '',
      detail: json['detail'] ?? '',
      remediation: json['remediation'] ?? '',
    );
  }
}

class OWASPComposeLintResultModel {
  final bool valid;
  final double score;
  final String grade;
  final int servicesAudited;
  final int criticalCount;
  final int highCount;
  final int mediumCount;
  final int lowCount;
  final List<OWASPComposeFindingModel> findings;
  final String hardeningSnippet;
  final String parseError;

  OWASPComposeLintResultModel({
    this.valid = true,
    this.score = 100.0,
    this.grade = 'A+',
    this.servicesAudited = 0,
    this.criticalCount = 0,
    this.highCount = 0,
    this.mediumCount = 0,
    this.lowCount = 0,
    this.findings = const [],
    this.hardeningSnippet = '',
    this.parseError = '',
  });

  factory OWASPComposeLintResultModel.fromJson(Map<String, dynamic> json) {
    final flist = <OWASPComposeFindingModel>[];
    if (json['findings'] is List) {
      for (final f in json['findings']) {
        if (f is Map<String, dynamic>) flist.add(OWASPComposeFindingModel.fromJson(f));
      }
    }
    return OWASPComposeLintResultModel(
      valid: json['valid'] != false,
      score: (json['score'] as num?)?.toDouble() ?? 0.0,
      grade: json['grade'] ?? 'F',
      servicesAudited: (json['services_audited'] as num?)?.toInt() ?? 0,
      criticalCount: (json['critical_count'] as num?)?.toInt() ?? 0,
      highCount: (json['high_count'] as num?)?.toInt() ?? 0,
      mediumCount: (json['medium_count'] as num?)?.toInt() ?? 0,
      lowCount: (json['low_count'] as num?)?.toInt() ?? 0,
      findings: flist,
      hardeningSnippet: json['hardening_snippet'] ?? '',
      parseError: json['parse_error'] ?? '',
    );
  }
}

class OWASPRemediationResultModel {
  final bool success;
  final String controlId;
  final List<String> actionsTaken;
  final String message;
  final double beforeScore;
  final double afterScore;
  final OWASPSummaryModel? updatedReport;

  OWASPRemediationResultModel({
    this.success = false,
    this.controlId = '',
    this.actionsTaken = const [],
    this.message = '',
    this.beforeScore = 0.0,
    this.afterScore = 0.0,
    this.updatedReport,
  });

  factory OWASPRemediationResultModel.fromJson(Map<String, dynamic> json) {
    return OWASPRemediationResultModel(
      success: json['success'] == true,
      controlId: json['control_id'] ?? '',
      actionsTaken: (json['actions_taken'] as List?)?.map((e) => e.toString()).toList() ?? const [],
      message: json['message'] ?? '',
      beforeScore: (json['before_score'] as num?)?.toDouble() ?? 0.0,
      afterScore: (json['after_score'] as num?)?.toDouble() ?? 0.0,
      updatedReport: json['updated_report'] is Map<String, dynamic>
          ? OWASPSummaryModel.fromJson(json['updated_report'])
          : null,
    );
  }
}

class OWASPComposeHardenResultModel {
  final bool success;
  final double beforeScore;
  final double afterScore;
  final List<String> changesApplied;
  final String hardenedYaml;
  final OWASPComposeLintResultModel? auditResult;

  OWASPComposeHardenResultModel({
    this.success = false,
    this.beforeScore = 0.0,
    this.afterScore = 0.0,
    this.changesApplied = const [],
    this.hardenedYaml = '',
    this.auditResult,
  });

  factory OWASPComposeHardenResultModel.fromJson(Map<String, dynamic> json) {
    return OWASPComposeHardenResultModel(
      success: json['success'] == true,
      beforeScore: (json['before_score'] as num?)?.toDouble() ?? 0.0,
      afterScore: (json['after_score'] as num?)?.toDouble() ?? 0.0,
      changesApplied: (json['changes_applied'] as List?)?.map((e) => e.toString()).toList() ?? const [],
      hardenedYaml: json['hardened_yaml'] ?? '',
      auditResult: json['audit_result'] is Map<String, dynamic>
          ? OWASPComposeLintResultModel.fromJson(json['audit_result'])
          : null,
    );
  }
}

class PCIDSSControlModel {
  final String id;
  final String requirement;
  final String goal;
  final String title;
  final String description;
  final String status;
  final double score;
  final String evidence;
  final String remediation;
  final bool autoRemediable;

  PCIDSSControlModel({
    required this.id,
    required this.requirement,
    required this.goal,
    required this.title,
    required this.description,
    required this.status,
    required this.score,
    required this.evidence,
    required this.remediation,
    this.autoRemediable = false,
  });

  factory PCIDSSControlModel.fromJson(Map<String, dynamic> json) {
    return PCIDSSControlModel(
      id: json['id']?.toString() ?? '',
      requirement: json['requirement']?.toString() ?? '',
      goal: json['goal']?.toString() ?? '',
      title: json['title']?.toString() ?? '',
      description: json['description']?.toString() ?? '',
      status: json['status']?.toString() ?? 'NON_COMPLIANT',
      score: (json['score'] as num?)?.toDouble() ?? 0.0,
      evidence: json['evidence']?.toString() ?? '',
      remediation: json['remediation']?.toString() ?? '',
      autoRemediable: json['auto_remediable'] == true,
    );
  }
}

class PCIDSSSummaryModel {
  final String evaluatedAt;
  final String standardVersion;
  final double overallScore;
  final String postureGrade;
  final String readiness;
  final Map<String, double> goalScores;
  final int compliantCount;
  final int partialCount;
  final int nonCompliantCount;
  final int totalControls;
  final List<PCIDSSControlModel> controls;

  PCIDSSSummaryModel({
    required this.evaluatedAt,
    required this.standardVersion,
    required this.overallScore,
    required this.postureGrade,
    required this.readiness,
    required this.goalScores,
    required this.compliantCount,
    required this.partialCount,
    required this.nonCompliantCount,
    required this.totalControls,
    required this.controls,
  });

  factory PCIDSSSummaryModel.fromJson(Map<String, dynamic> json) {
    final goals = <String, double>{};
    if (json['goal_scores'] is Map) {
      (json['goal_scores'] as Map).forEach((k, v) {
        goals[k.toString()] = (v as num?)?.toDouble() ?? 0.0;
      });
    }
    final ctrls = (json['controls'] as List? ?? [])
        .whereType<Map<String, dynamic>>()
        .map(PCIDSSControlModel.fromJson)
        .toList();
    return PCIDSSSummaryModel(
      evaluatedAt: json['evaluated_at']?.toString() ?? '',
      standardVersion: json['standard_version']?.toString() ?? 'PCI-DSS v4.0',
      overallScore: (json['overall_score'] as num?)?.toDouble() ?? 0.0,
      postureGrade: json['posture_grade']?.toString() ?? 'D',
      readiness: json['readiness']?.toString() ?? 'INSUFFICIENT',
      goalScores: goals,
      compliantCount: (json['compliant_count'] as num?)?.toInt() ?? 0,
      partialCount: (json['partial_count'] as num?)?.toInt() ?? 0,
      nonCompliantCount: (json['non_compliant_count'] as num?)?.toInt() ?? 0,
      totalControls: (json['total_controls'] as num?)?.toInt() ?? ctrls.length,
      controls: ctrls,
    );
  }
}

class SOC2ControlModel {
  final String id;
  final String criteria;
  final String category;
  final String title;
  final String description;
  final String status;
  final double score;
  final String evidence;
  final String remediation;
  final bool autoRemediable;

  SOC2ControlModel({
    required this.id,
    required this.criteria,
    required this.category,
    required this.title,
    required this.description,
    required this.status,
    required this.score,
    required this.evidence,
    required this.remediation,
    this.autoRemediable = false,
  });

  factory SOC2ControlModel.fromJson(Map<String, dynamic> json) {
    return SOC2ControlModel(
      id: json['id']?.toString() ?? '',
      criteria: json['criteria']?.toString() ?? '',
      category: json['category']?.toString() ?? '',
      title: json['title']?.toString() ?? '',
      description: json['description']?.toString() ?? '',
      status: json['status']?.toString() ?? 'NON_COMPLIANT',
      score: (json['score'] as num?)?.toDouble() ?? 0.0,
      evidence: json['evidence']?.toString() ?? '',
      remediation: json['remediation']?.toString() ?? '',
      autoRemediable: json['auto_remediable'] == true,
    );
  }
}

class SOC2SummaryModel {
  final String evaluatedAt;
  final String standardVersion;
  final double overallScore;
  final String postureGrade;
  final String readiness;
  final double securityScore;
  final double availabilityScore;
  final double processingScore;
  final double confidentialityScore;
  final double privacyScore;
  final int compliantCount;
  final int partialCount;
  final int nonCompliantCount;
  final int totalControls;
  final List<SOC2ControlModel> controls;

  SOC2SummaryModel({
    required this.evaluatedAt,
    required this.standardVersion,
    required this.overallScore,
    required this.postureGrade,
    required this.readiness,
    required this.securityScore,
    required this.availabilityScore,
    required this.processingScore,
    required this.confidentialityScore,
    required this.privacyScore,
    required this.compliantCount,
    required this.partialCount,
    required this.nonCompliantCount,
    required this.totalControls,
    required this.controls,
  });

  factory SOC2SummaryModel.fromJson(Map<String, dynamic> json) {
    final ctrls = (json['controls'] as List? ?? [])
        .whereType<Map<String, dynamic>>()
        .map(SOC2ControlModel.fromJson)
        .toList();
    return SOC2SummaryModel(
      evaluatedAt: json['evaluated_at']?.toString() ?? '',
      standardVersion: json['standard_version']?.toString() ?? 'AICPA SOC 2 Type II (TSC)',
      overallScore: (json['overall_score'] as num?)?.toDouble() ?? 0.0,
      postureGrade: json['posture_grade']?.toString() ?? 'D',
      readiness: json['readiness']?.toString() ?? 'INSUFFICIENT',
      securityScore: (json['security_score'] as num?)?.toDouble() ?? 0.0,
      availabilityScore: (json['availability_score'] as num?)?.toDouble() ?? 0.0,
      processingScore: (json['processing_score'] as num?)?.toDouble() ?? 0.0,
      confidentialityScore: (json['confidentiality_score'] as num?)?.toDouble() ?? 0.0,
      privacyScore: (json['privacy_score'] as num?)?.toDouble() ?? 0.0,
      compliantCount: (json['compliant_count'] as num?)?.toInt() ?? 0,
      partialCount: (json['partial_count'] as num?)?.toInt() ?? 0,
      nonCompliantCount: (json['non_compliant_count'] as num?)?.toInt() ?? 0,
      totalControls: (json['total_controls'] as num?)?.toInt() ?? ctrls.length,
      controls: ctrls,
    );
  }
}

class UniversalRemediationResultModel {
  final bool success;
  final String standard;
  final String controlId;
  final List<String> actionsTaken;
  final List<String> standardsImpacted;
  final double beforeOverall;
  final double afterOverall;
  final String message;

  UniversalRemediationResultModel({
    this.success = false,
    this.standard = 'ALL',
    this.controlId = '',
    this.actionsTaken = const [],
    this.standardsImpacted = const [],
    this.beforeOverall = 0.0,
    this.afterOverall = 0.0,
    this.message = '',
  });

  factory UniversalRemediationResultModel.fromJson(Map<String, dynamic> json) {
    return UniversalRemediationResultModel(
      success: json['success'] == true,
      standard: json['standard']?.toString() ?? 'ALL',
      controlId: json['control_id']?.toString() ?? '',
      actionsTaken: (json['actions_taken'] as List? ?? []).map((e) => e.toString()).toList(),
      standardsImpacted: (json['standards_impacted'] as List? ?? []).map((e) => e.toString()).toList(),
      beforeOverall: (json['before_overall'] as num?)?.toDouble() ?? 0.0,
      afterOverall: (json['after_overall'] as num?)?.toDouble() ?? 0.0,
      message: json['message']?.toString() ?? '',
    );
  }
}
