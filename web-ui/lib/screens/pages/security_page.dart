import 'dart:convert';
import 'dart:html' as html;
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import '../../models/models.dart';
import '../../services/api_service.dart';


part 'security/security_identity_part.dart';
part 'security/security_audit_siem_part.dart';
part 'security/security_compliance_nis2_part.dart';
part 'security/security_ens_part.dart';
part 'security/security_cis_docker_part.dart';
part 'security/security_iso_dora_part.dart';
part 'security/security_owasp_part.dart';
part 'security/security_git_credentials_part.dart';
part 'security/security_praetorian_secrets_part.dart';
part 'security/security_pcidss_soc2_part.dart';

class SecurityPage extends StatefulWidget {
  final DashboardState state;
  final VoidCallback onRefresh;
  final int selectedSubIndex;

  const SecurityPage({
    super.key,
    required this.state,
    required this.onRefresh,
    this.selectedSubIndex = 0,
  });

  @override
  State<SecurityPage> createState() => _SecurityPageState();
}

class _SecurityPageState extends State<SecurityPage> with SingleTickerProviderStateMixin {
  late TabController _tabController;

  // LDAP State
  List<LDAPConfig> _ldapConfigs = [];
  bool _ldapLoading = true;
  String? _ldapError;

  // Local Users State
  List<LocalUser> _localUsers = [];
  bool _usersLoading = true;
  String? _usersError;

  // Audit Logs State
  List<AuditLog> _auditLogs = [];
  bool _auditLoading = true;
  String? _auditError;
  String _selectedProviderFilter = "";

  // OIDC / SSO State
  List<OIDCConfig> _oidcConfigs = [];
  List<OIDCProviderPreset> _oidcPresets = [];
  bool _oidcLoading = true;
  String? _oidcError;

  // SIEM & ENS Global Security State (ENS op.mon.1, op.acc.2)
  SIEMConfig? _siemConfig;
  SIEMStats? _siemStats;
  bool _siemLoading = true;
  bool _siemSaving = false;
  bool _siemTesting = false;

  // Forensic Audit Verification (SHA-256 Hash Chain)
  AuditVerificationResult? _auditVerification;
  bool _verifyingAudit = false;

  // Continuous Compliance Overview State
  ComplianceOverviewModel? _complianceOverview;
  bool _complianceOverviewLoading = true;
  bool _evaluatingAllCompliance = false;

  // Compliance Suite State (NIS 2, CIS Docker & ENS)
  String _selectedComplianceStandard = "NIS2"; // "NIS2", "CIS", "ENS", "ISO27001"

  // NIS 2 Compliance State (Directive (EU) 2022/2555)
  NIS2SummaryModel? _nis2Summary;
  bool _nis2Loading = true;
  String? _nis2Error;
  String _nis2DomainFilter = "ALL";

  // CIS Docker Benchmark v1.6.0 Compliance State
  CISDockerSummaryModel? _cisSummary;
  bool _cisLoading = true;
  String? _cisError;
  String _cisSectionFilter = "ALL"; // ALL, 1, 2, 3, 4, 5, 6
  String _cisLevelFilter = "ALL"; // ALL, Level 1, Level 2
  String _cisStatusFilter = "ALL"; // ALL, ISSUES, PASS, WARN, FAIL, INFO

  // ENS Compliance State (RD 311/2022)
  ENSSummaryModel? _ensSummary;
  bool _ensLoading = true;
  String? _ensError;
  String _ensLevelFilter = "ALL";

  // ISO/IEC 27001:2022 Annex A Compliance State
  ISO27001SummaryModel? _isoSummary;
  bool _isoLoading = true;
  String? _isoError;
  String _isoThemeFilter = "ALL"; // ALL, A.5, A.8
  String _isoStatusFilter = "ALL"; // ALL, ISSUES, COMPLIANT, PARTIAL, NON_COMPLIANT

  // DORA Compliance State (Regulation (EU) 2022/2554)
  DORASummaryModel? _doraSummary;
  bool _doraLoading = true;
  String? _doraError;
  String _doraPillarFilter = "ALL";
  String _doraStatusFilter = "ALL";

  // OWASP Security Suite State (Top 10 Web, API, ASVS L2, Docker, LLM, DAST & Compose Auditor)
  OWASPSummaryModel? _owaspSummary;
  bool _owaspLoading = true;
  String _owaspSubView = 'compliance'; // 'compliance', 'dast', 'compose'
  String _owaspDomainFilter = 'ALL';
  String _owaspStatusFilter = 'ALL';
  List<OWASPDASTResultModel> _owaspDastHistory = [];
  OWASPDASTResultModel? _owaspLatestDast;
  bool _owaspDastRunning = false;
  bool _owaspDastProbeWaf = true;
  bool _owaspDastIncludeZap = false;
  final TextEditingController _owaspDastUrlCtrl = TextEditingController(text: 'http://127.0.0.1:4001');
  final TextEditingController _owaspComposeCtrl = TextEditingController();
  OWASPComposeLintResultModel? _owaspComposeResult;
  bool _owaspComposeLinting = false;
  bool _owaspRemediating = false;
  String? _owaspRemediatingId;
  String? _owaspSelectedStackId;
  List<String> _owaspLastChanges = [];

  // Git Credentials Vault State (AES-256-GCM)
  List<GitCredentialModel> _gitCredentials = [];
  bool _gitCredsLoading = false;

  // vault-secrets (OpenBao Secrets & Access Tokens) State
  List<PraetorianSecret> _praetorianSecrets = [];
  List<VaultAccessTokenModel> _vaultTokens = [];
  Map<String, dynamic>? _vaultStatus;
  bool _praetorianLoading = false;
  bool _praetorianBusy = false;
  String _vaultSecretsSubView = 'secrets'; // 'secrets' | 'tokens'
  String _vaultSecretSearch = '';
  String _vaultSecretScopeFilter = 'ALL';

  // Built-in Regulatory Standards (PCI-DSS v4.0, SOC 2 Type II & Universal Remediator)
  PCIDSSSummaryModel? _pcidssSummary;
  bool _pcidssLoading = false;
  String _pcidssStatusFilter = 'ALL';
  SOC2SummaryModel? _soc2Summary;
  bool _soc2Loading = false;
  String _soc2CategoryFilter = 'ALL';
  String _soc2StatusFilter = 'ALL';
  bool _universalRemediating = false;

  void _praetorianSetBusy(bool busy) {
    if (mounted) setState(() => _praetorianBusy = busy);
  }

  @override
  void initState() {
    super.initState();
    final origin = html.window.location.origin;
    if (origin.isNotEmpty) {
      _owaspDastUrlCtrl.text = origin;
    }
    _tabController = TabController(
      length: 8,
      vsync: this,
      initialIndex: widget.selectedSubIndex.clamp(0, 7),
    );
    _tabController.addListener(() {
      if (!_tabController.indexIsChanging && mounted) {
        if (_tabController.index == 0 && _localUsers.isEmpty && !_usersLoading) {
          _loadLocalUsers();
        } else if (_tabController.index == 4) {
          if (_complianceOverview == null && !_complianceOverviewLoading) {
            _loadComplianceOverview();
          }
          if (_nis2Summary == null && !_nis2Loading) _loadNIS2Status();
          if (_cisSummary == null && !_cisLoading) _loadCISStatus();
          if (_ensSummary == null && !_ensLoading) _loadENSStatus();
          if (_isoSummary == null && !_isoLoading) _loadISO27001Status();
          if (_doraSummary == null && !_doraLoading) _loadDORAStatus();
          if (_owaspSummary == null && !_owaspLoading) _loadOWASPStatus();
          if (_pcidssSummary == null && !_pcidssLoading) _loadPCIDSSStatus();
          if (_soc2Summary == null && !_soc2Loading) _loadSOC2Status();
        } else if (_tabController.index == 5) {
          if (_owaspSummary == null && !_owaspLoading) _loadOWASPStatus();
          if (_pcidssSummary == null && !_pcidssLoading) _loadPCIDSSStatus();
          if (_soc2Summary == null && !_soc2Loading) _loadSOC2Status();
          if (_owaspDastHistory.isEmpty) _loadOWASPDASTHistory();
        } else if (_tabController.index == 7) {
          _loadPraetorianSecrets();
        }
      }
    });
    _loadAllData();
  }

  @override
  void didUpdateWidget(SecurityPage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.selectedSubIndex != widget.selectedSubIndex) {
      final target = widget.selectedSubIndex.clamp(0, 7);
      if (_tabController.index != target) {
        _tabController.animateTo(target);
      }
    }
  }

  @override
  void dispose() {
    _owaspDastUrlCtrl.dispose();
    _owaspComposeCtrl.dispose();
    _tabController.dispose();
    super.dispose();
  }

  Future<void> _loadAllData() async {
    _loadLDAPConfigs();
    _loadLocalUsers();
    _loadAuditLogs();
    _loadOIDCConfigs();
    _loadSIEMConfig();
    _verifyAuditChain();
    _loadComplianceOverview();
    _loadNIS2Status();
    _loadCISStatus();
    _loadENSStatus();
    _loadISO27001Status();
    _loadDORAStatus();
    _loadOWASPStatus();
    _loadGitCredentials();
    if (widget.state.modules.secretsEnabled) {
      _loadPraetorianSecrets();
    }
    _loadPCIDSSStatus();
    _loadSOC2Status();
  }

  Future<void> _loadPCIDSSStatus() async {
    if (!mounted) return;
    setState(() => _pcidssLoading = true);
    try {
      final summary = await ApiService.fetchPCIDSSStatus();
      if (!mounted) return;
      setState(() {
        _pcidssSummary = summary;
        _pcidssLoading = false;
      });
    } catch (_) {
      if (mounted) setState(() => _pcidssLoading = false);
    }
  }

  Future<void> _loadSOC2Status() async {
    if (!mounted) return;
    setState(() => _soc2Loading = true);
    try {
      final summary = await ApiService.fetchSOC2Status();
      if (!mounted) return;
      setState(() {
        _soc2Summary = summary;
        _soc2Loading = false;
      });
    } catch (_) {
      if (mounted) setState(() => _soc2Loading = false);
    }
  }

  Future<void> _runUniversalRemediation(String standard, {String controlId = ''}) async {
    if (!mounted) return;
    setState(() => _universalRemediating = true);
    try {
      final res = standard == 'ALL' && controlId.isEmpty
          ? await ApiService.remediateComplianceAll()
          : await ApiService.remediateCompliance(standard: standard, controlId: controlId);
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(res.message),
          backgroundColor: const Color(0xFF10B981),
        ),
      );
      await _loadAllData();
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text('Remediation failed: $e'),
          backgroundColor: Colors.redAccent,
        ),
      );
    } finally {
      if (mounted) setState(() => _universalRemediating = false);
    }
  }

  Future<void> _loadPraetorianSecrets() async {
    if (!mounted) return;
    setState(() => _praetorianLoading = true);
    try {
      final list = await ApiService.listPraetorianSecrets();
      final status = await ApiService.getPraetorianVaultStatus();
      List<VaultAccessTokenModel> tokens = [];
      try {
        tokens = await ApiService.listVaultAccessTokens();
      } catch (_) {}
      if (!mounted) return;
      setState(() {
        _praetorianSecrets = list;
        _vaultTokens = tokens;
        _vaultStatus = status;
        _praetorianLoading = false;
      });
    } catch (_) {
      if (mounted) setState(() => _praetorianLoading = false);
    }
  }

  Future<void> _loadGitCredentials() async {
    if (!mounted) return;
    setState(() => _gitCredsLoading = true);
    final creds = await ApiService.fetchGitCredentials();
    if (!mounted) return;
    setState(() {
      _gitCredentials = creds;
      _gitCredsLoading = false;
    });
  }

  Future<void> _loadOWASPStatus() async {
    setState(() => _owaspLoading = true);
    try {
      final summary = await ApiService.fetchOWASPStatus();
      if (mounted) {
        setState(() {
          _owaspSummary = summary;
          _owaspLoading = false;
        });
      }
    } catch (_) {
      if (mounted) setState(() => _owaspLoading = false);
    }
  }

  Future<void> _loadOWASPDASTHistory() async {
    final hist = await ApiService.fetchOWASPDASTHistory();
    if (mounted) setState(() => _owaspDastHistory = hist);
  }

  Future<void> _runOWASPDAST() async {
    final target = _owaspDastUrlCtrl.text.trim();
    if (target.isEmpty) return;
    setState(() => _owaspDastRunning = true);
    try {
      final res = await ApiService.runOWASPDASTScan(
        targetUrl: target,
        probeWaf: _owaspDastProbeWaf,
        includeZap: _owaspDastIncludeZap,
      );
      if (mounted) {
        setState(() {
          _owaspLatestDast = res;
          _owaspDastRunning = false;
        });
        _loadOWASPDASTHistory();
      }
    } catch (e) {
      if (mounted) {
        setState(() => _owaspDastRunning = false);
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('DAST Error: $e'), backgroundColor: Colors.red));
      }
    }
  }

  Future<void> _runOWASPComposeLint() async {
    final yaml = _owaspComposeCtrl.text.trim();
    if (yaml.isEmpty) return;
    setState(() => _owaspComposeLinting = true);
    try {
      final res = await ApiService.lintComposeOWASP(yaml);
      if (mounted) {
        setState(() {
          _owaspComposeResult = res;
          _owaspComposeLinting = false;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() => _owaspComposeLinting = false);
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('Lint Error: $e'), backgroundColor: Colors.red));
      }
    }
  }

  Future<void> _downloadOWASPReport(String format) async {
    final content = await ApiService.fetchOWASPReport(format: format);
    if (content == null || !mounted) return;
    final ext = format == 'json' ? 'json' : 'md';
    final mime = format == 'json' ? 'application/json' : 'text/markdown';
    final blob = html.Blob([content], mime);
    final url = html.Url.createObjectUrlFromBlob(blob);
    final a = html.AnchorElement(href: url)
      ..setAttribute('download', 'owasp-compliance-report.$ext')
      ..click();
    html.Url.revokeObjectUrl(url);
    a.remove();
  }

  Future<void> _remediateOWASPControl(String controlId) async {
    setState(() {
      _owaspRemediating = true;
      _owaspRemediatingId = controlId;
    });
    try {
      final res = await ApiService.remediateOWASPControl(controlId);
      if (mounted) {
        setState(() {
          if (res.updatedReport != null) _owaspSummary = res.updatedReport;
          _owaspRemediating = false;
          _owaspRemediatingId = null;
        });
        _loadComplianceOverview();
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text(res.message),
            backgroundColor: const Color(0xFF10B981),
            behavior: SnackBarBehavior.floating,
            duration: const Duration(seconds: 5),
          ),
        );
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _owaspRemediating = false;
          _owaspRemediatingId = null;
        });
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Remediation failed: $e'), backgroundColor: Colors.redAccent),
        );
      }
    }
  }

  Future<void> _remediateAllSafeOWASP() async {
    setState(() {
      _owaspRemediating = true;
      _owaspRemediatingId = 'all-safe';
    });
    try {
      final res = await ApiService.remediateAllSafeOWASP();
      if (mounted) {
        setState(() {
          if (res.updatedReport != null) _owaspSummary = res.updatedReport;
          _owaspRemediating = false;
          _owaspRemediatingId = null;
        });
        _loadComplianceOverview();
        showDialog(
          context: context,
          builder: (ctx) => AlertDialog(
            title: const Row(
              children: [
                Icon(Icons.auto_fix_high, color: Color(0xFF10B981)),
                SizedBox(width: 8),
                Text('OWASP Auto-Remediation Applied'),
              ],
            ),
            content: SizedBox(
              width: 500,
              child: SingleChildScrollView(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(res.message, style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 13)),
                    const SizedBox(height: 12),
                    ...res.actionsTaken.map((a) => Padding(
                          padding: const EdgeInsets.only(bottom: 6),
                          child: Row(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              const Icon(Icons.check_circle, size: 15, color: Color(0xFF10B981)),
                              const SizedBox(width: 8),
                              Expanded(child: Text(a, style: const TextStyle(fontSize: 12))),
                            ],
                          ),
                        )),
                  ],
                ),
              ),
            ),
            actions: [
              FilledButton(onPressed: () => Navigator.of(ctx).pop(), child: const Text('Done')),
            ],
          ),
        );
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _owaspRemediating = false;
          _owaspRemediatingId = null;
        });
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Bulk remediation failed: $e'), backgroundColor: Colors.redAccent),
        );
      }
    }
  }

  Future<void> _hardenOWASPCompose() async {
    final yaml = _owaspComposeCtrl.text.trim();
    if (yaml.isEmpty) return;
    setState(() => _owaspComposeLinting = true);
    try {
      final res = await ApiService.hardenComposeOWASP(yaml);
      if (mounted) {
        setState(() {
          _owaspComposeCtrl.text = res.hardenedYaml;
          _owaspComposeResult = res.auditResult;
          _owaspLastChanges = res.changesApplied;
          _owaspComposeLinting = false;
        });
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text(
              'Auto-hardened Compose YAML: ${res.beforeScore.toStringAsFixed(1)}% -> ${res.afterScore.toStringAsFixed(1)}% (${res.changesApplied.length} fixes)',
            ),
            backgroundColor: const Color(0xFF10B981),
            behavior: SnackBarBehavior.floating,
          ),
        );
      }
    } catch (e) {
      if (mounted) {
        setState(() => _owaspComposeLinting = false);
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Auto-hardening failed: $e'), backgroundColor: Colors.redAccent),
        );
      }
    }
  }

  Future<void> _saveHardenedComposeToStack() async {
    final stackId = _owaspSelectedStackId;
    if (stackId == null || stackId.isEmpty) return;
    final ok = await ApiService.updateStackCompose(stackId, _owaspComposeCtrl.text);
    if (mounted) {
      if (ok) {
        widget.onRefresh();
        _loadOWASPStatus();
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text('Hardened Compose saved to stack! Redeploy the stack from Legions to apply to running containers.'),
            backgroundColor: Color(0xFF10B981),
            behavior: SnackBarBehavior.floating,
          ),
        );
      } else {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('Failed to save Compose to stack'), backgroundColor: Colors.redAccent),
        );
      }
    }
  }

  Future<void> _confirmAndRemediateOWASPControl(OWASPControlModel control) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Row(
          children: [
            const Icon(Icons.auto_fix_high, color: Color(0xFF10B981)),
            const SizedBox(width: 8),
            Expanded(child: Text('Remediate ${control.reference}', style: const TextStyle(fontSize: 16))),
          ],
        ),
        content: SizedBox(
          width: 480,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(control.title, style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 13)),
              const SizedBox(height: 8),
              Container(
                width: double.infinity,
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  color: Colors.amber.withValues(alpha: 0.1),
                  borderRadius: BorderRadius.circular(8),
                  border: Border.all(color: Colors.amber.withValues(alpha: 0.35)),
                ),
                child: Text('Current Status: ${control.evidence}', style: const TextStyle(fontSize: 11, fontFamily: 'monospace')),
              ),
              const SizedBox(height: 12),
              const Text('Action to apply:', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 12, color: Color(0xFF10B981))),
              const SizedBox(height: 4),
              Text(
                control.autoFixLabel.isNotEmpty ? '${control.autoFixLabel} — ${control.remediation}' : control.remediation,
                style: const TextStyle(fontSize: 12),
              ),
              const SizedBox(height: 10),
              const Text(
                '• Updates cluster configuration immediately (Caddy WAF / Security Policy / eBPF Zero-Trust).\n'
                '• Records an immutable SHA-256 entry in Forensic Audit Log.\n'
                '• Automatically re-evaluates the OWASP compliance score.',
                style: TextStyle(fontSize: 11, color: Colors.grey),
              ),
            ],
          ),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.of(ctx).pop(false), child: const Text('Cancel')),
          FilledButton.icon(
            style: FilledButton.styleFrom(backgroundColor: const Color(0xFF10B981), foregroundColor: Colors.black),
            onPressed: () => Navigator.of(ctx).pop(true),
            icon: const Icon(Icons.bolt, size: 16),
            label: const Text('Apply Remediation Now', style: TextStyle(fontWeight: FontWeight.bold)),
          ),
        ],
      ),
    );
    if (confirmed == true) {
      await _remediateOWASPControl(control.id);
    }
  }

  Future<void> _remediateDASTFinding(OWASPDASTFindingModel finding) async {
    if (!finding.autoFixable || finding.remediateControlId.isEmpty) return;
    setState(() {
      _owaspRemediating = true;
      _owaspRemediatingId = '${finding.wstgCode}:${finding.title}';
    });
    try {
      final res = await ApiService.remediateOWASPControl(finding.remediateControlId);
      if (mounted) {
        setState(() {
          if (res.updatedReport != null) _owaspSummary = res.updatedReport;
          _owaspRemediating = false;
          _owaspRemediatingId = null;
        });
        _loadComplianceOverview();
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('${res.message} — Re-scanning target URL to verify fix...'),
            backgroundColor: const Color(0xFF10B981),
            behavior: SnackBarBehavior.floating,
            duration: const Duration(seconds: 5),
          ),
        );
        await _runOWASPDAST();
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _owaspRemediating = false;
          _owaspRemediatingId = null;
        });
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('DAST remediation failed: $e'), backgroundColor: Colors.redAccent),
        );
      }
    }
  }

  Future<void> _remediateAllDASTFindings(OWASPDASTResultModel latest) async {
    final controlIds = <String>{};
    for (final f in latest.findings) {
      if (f.status != 'PASS' && f.autoFixable && f.remediateControlId.isNotEmpty) {
        controlIds.add(f.remediateControlId);
      }
    }
    if (controlIds.isEmpty) return;
    setState(() {
      _owaspRemediating = true;
      _owaspRemediatingId = 'dast-all';
    });
    final appliedActions = <String>[];
    try {
      for (final cid in controlIds) {
        final res = await ApiService.remediateOWASPControl(cid);
        if (res.updatedReport != null) {
          _owaspSummary = res.updatedReport;
        }
        appliedActions.addAll(res.actionsTaken);
      }
      if (mounted) {
        setState(() {
          _owaspRemediating = false;
          _owaspRemediatingId = null;
        });
        _loadComplianceOverview();
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('Applied ${appliedActions.length} remediation(s) for DAST findings — Re-scanning URL...'),
            backgroundColor: const Color(0xFF10B981),
            behavior: SnackBarBehavior.floating,
            duration: const Duration(seconds: 5),
          ),
        );
        await _runOWASPDAST();
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _owaspRemediating = false;
          _owaspRemediatingId = null;
        });
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Bulk DAST remediation failed: $e'), backgroundColor: Colors.redAccent),
        );
      }
    }
  }

  void _openOWASPComposeAuditor({bool autoLoadFirstStack = true}) {
    setState(() => _owaspSubView = 'compose');
    if (autoLoadFirstStack && _owaspComposeCtrl.text.trim().isEmpty && widget.state.stacks.isNotEmpty) {
      final candidate = widget.state.stacks.firstWhere(
        (s) => s.rawComposeFile.trim().isNotEmpty,
        orElse: () => widget.state.stacks.first,
      );
      if (candidate.rawComposeFile.trim().isNotEmpty) {
        setState(() {
          _owaspSelectedStackId = candidate.id;
          _owaspLastChanges = [];
        });
        _owaspComposeCtrl.text = candidate.rawComposeFile;
        _runOWASPComposeLint();
      }
    }
  }

  void _showOWASPManualGuideDialog({
    required String title,
    required String reference,
    required String evidence,
    required String remediation,
    String? cliCommand,
  }) {
    showDialog(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Row(
          children: [
            const Icon(Icons.menu_book_outlined, color: Color(0xFF06B6D4)),
            const SizedBox(width: 8),
            Expanded(child: Text('Guided Remediation — $reference', style: const TextStyle(fontSize: 16))),
          ],
        ),
        content: SizedBox(
          width: 480,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(title, style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 13)),
              const SizedBox(height: 8),
              Text('Detected Evidence:\n$evidence', style: const TextStyle(fontSize: 11, fontFamily: 'monospace')),
              const SizedBox(height: 12),
              const Text('Recommended Fix:', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 12, color: Color(0xFF10B981))),
              const SizedBox(height: 4),
              Text(remediation, style: const TextStyle(fontSize: 12)),
              if (cliCommand != null && cliCommand.isNotEmpty) ...[
                const SizedBox(height: 12),
                const Text('CLI Equivalent:', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 11)),
                const SizedBox(height: 4),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(8),
                  decoration: BoxDecoration(color: const Color(0xFF0B1120), borderRadius: BorderRadius.circular(6)),
                  child: SelectableText(cliCommand, style: const TextStyle(fontFamily: 'monospace', fontSize: 11, color: Color(0xFFA5F3FC))),
                ),
              ],
            ],
          ),
        ),
        actions: [
          FilledButton(onPressed: () => Navigator.of(ctx).pop(), child: const Text('Got it')),
        ],
      ),
    );
  }

  Future<void> _loadComplianceOverview() async {
    setState(() => _complianceOverviewLoading = true);
    try {
      final overview = await ApiService.fetchComplianceOverview();
      if (mounted) {
        setState(() {
          _complianceOverview = overview;
          _complianceOverviewLoading = false;
        });
      }
    } catch (_) {
      if (mounted) setState(() => _complianceOverviewLoading = false);
    }
  }

  Future<void> _evaluateAllCompliance() async {
    setState(() => _evaluatingAllCompliance = true);
    try {
      final overview = await ApiService.evaluateAllCompliance();
      if (mounted) {
        setState(() {
          _complianceOverview = overview;
          _evaluatingAllCompliance = false;
        });
      }
      // Concurrently reload all active standard summaries
      await Future.wait([
        _loadNIS2Status(),
        _loadCISStatus(),
        _loadENSStatus(),
        _loadISO27001Status(),
        _loadDORAStatus(),
        _loadOWASPStatus(),
      ]);
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Row(
              children: const [
                Icon(Icons.verified_user_rounded, color: Colors.white, size: 20),
                SizedBox(width: 10),
                Text("Audit synchronized: All regulatory frameworks have been re-evaluated."),
              ],
            ),
            backgroundColor: const Color(0xFF10B981),
            behavior: SnackBarBehavior.floating,
            duration: const Duration(seconds: 4),
          ),
        );
      }
    } catch (e) {
      if (mounted) {
        setState(() => _evaluatingAllCompliance = false);
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text("Error during cluster re-evaluation: $e"),
            backgroundColor: Colors.redAccent,
            behavior: SnackBarBehavior.floating,
          ),
        );
      }
    }
  }

  Future<void> _loadNIS2Status() async {
    setState(() {
      _nis2Loading = true;
      _nis2Error = null;
    });
    try {
      final summary = await ApiService.fetchNIS2Status();
      if (mounted) {
        setState(() {
          _nis2Summary = summary;
          _nis2Loading = false;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _nis2Error = e.toString();
          _nis2Loading = false;
        });
      }
    }
  }

  Future<void> _loadENSStatus() async {
    setState(() {
      _ensLoading = true;
      _ensError = null;
    });
    try {
      final summary = await ApiService.fetchENSStatus();
      if (mounted) {
        setState(() {
          _ensSummary = summary;
          _ensLoading = false;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _ensError = e.toString();
          _ensLoading = false;
        });
      }
    }
  }

  Future<void> _loadCISStatus() async {
    setState(() {
      _cisLoading = true;
      _cisError = null;
    });
    try {
      final summary = await ApiService.fetchCISDockerStatus();
      if (mounted) {
        setState(() {
          _cisSummary = summary;
          _cisLoading = false;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _cisError = e.toString();
          _cisLoading = false;
        });
      }
    }
  }

  Future<void> _loadISO27001Status() async {
    setState(() {
      _isoLoading = true;
      _isoError = null;
    });
    try {
      final summary = await ApiService.fetchISO27001Status();
      if (mounted) {
        setState(() {
          _isoSummary = summary;
          _isoLoading = false;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _isoError = e.toString();
          _isoLoading = false;
        });
      }
    }
  }

  Future<void> _loadDORAStatus() async {
    setState(() {
      _doraLoading = true;
      _doraError = null;
    });
    try {
      final summary = await ApiService.fetchDORAStatus();
      if (mounted) {
        setState(() {
          _doraSummary = summary;
          _doraLoading = false;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _doraError = e.toString();
          _doraLoading = false;
        });
      }
    }
  }

  Future<void> _loadSIEMConfig() async {
    setState(() => _siemLoading = true);
    final status = await ApiService.fetchSIEMStatus();
    if (mounted) {
      setState(() {
        if (status != null) {
          _siemConfig = status.config;
          _siemStats = status.stats;
        }
        _siemLoading = false;
      });
    }
  }

  Future<void> _verifyAuditChain() async {
    setState(() => _verifyingAudit = true);
    final res = await ApiService.verifyAuditChain();
    if (mounted) {
      setState(() {
        _auditVerification = res;
        _verifyingAudit = false;
      });
    }
  }

  Future<void> _loadOIDCConfigs() async {
    setState(() {
      _oidcLoading = true;
      _oidcError = null;
    });
    try {
      final configs = await ApiService.fetchOIDCConfigs();
      final presets = await ApiService.fetchOIDCPresets();
      if (mounted) {
        setState(() {
          _oidcConfigs = configs;
          _oidcPresets = presets;
          _oidcLoading = false;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _oidcError = e.toString();
          _oidcLoading = false;
        });
      }
    }
  }

  Future<void> _loadLDAPConfigs() async {
    setState(() {
      _ldapLoading = true;
      _ldapError = null;
    });
    try {
      final configs = await ApiService.fetchLDAPConfigs();
      if (mounted) {
        setState(() {
          _ldapConfigs = configs;
          _ldapLoading = false;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _ldapError = e.toString();
          _ldapLoading = false;
        });
      }
    }
  }

  LocalUser _defaultAdminFallback() {
    final nowIso = DateTime.now().toUtc().toIso8601String();
    return LocalUser(
      id: 'local-admin',
      username: 'admin',
      displayName: 'Cluster Administrator',
      email: 'admin@gubernator.local',
      role: 'admin',
      enabled: true,
      mfaEnabled: false,
      createdAt: nowIso,
      updatedAt: nowIso,
    );
  }

  Future<void> _loadLocalUsers() async {
    setState(() {
      _usersLoading = true;
      _usersError = null;
    });
    try {
      final users = await ApiService.fetchLocalUsers();
      if (mounted) {
        setState(() {
          _localUsers = users.isNotEmpty ? users : [_defaultAdminFallback()];
          _usersLoading = false;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          if (_localUsers.isEmpty) {
            _localUsers = [_defaultAdminFallback()];
          }
          _usersError = null;
          _usersLoading = false;
        });
      }
    }
  }

  Future<void> _loadAuditLogs() async {
    setState(() {
      _auditLoading = true;
      _auditError = null;
    });
    try {
      final logs = await ApiService.fetchAuditLogs(provider: _selectedProviderFilter);
      if (mounted) {
        setState(() {
          _auditLogs = logs;
          _auditLoading = false;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _auditError = e.toString();
          _auditLoading = false;
        });
      }
    }
  }

  void _updateState(VoidCallback fn) {
    if (mounted) setState(fn);
  }

  void _showSnackBar(String message, {bool isError = false}) {
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        content: Text(message),
        backgroundColor: isError ? Colors.red.shade700 : null,
        duration: const Duration(seconds: 4),
      ),
    );
  }


  // ---------------------------------------------------------------------------
  // UI BUILD METHOD & TABS
  // ---------------------------------------------------------------------------
  @override
  Widget build(BuildContext context) {
    final isDark = Theme.of(context).brightness == Brightness.dark;
    final primaryColor = Theme.of(context).colorScheme.primary;

    return Scaffold(
      backgroundColor: Colors.transparent,
      body: Padding(
        padding: const EdgeInsets.all(24),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            // Page Header
            Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        children: [
                          Icon(Icons.shield_outlined, color: primaryColor, size: 26),
                          const SizedBox(width: 10),
                          const Flexible(
                            child: Text(
                              "Security, Directory & User Access Control",
                              style: TextStyle(fontSize: 20, fontWeight: FontWeight.bold),
                              overflow: TextOverflow.ellipsis,
                            ),
                          ),
                        ],
                      ),
                      const SizedBox(height: 4),
                      Text(
                        "Local user accounts, Active Directory/LDAP servers, RBAC policies, and audit access logs.",
                        style: TextStyle(
                          fontSize: 13,
                          color: Theme.of(context).colorScheme.onSurface.withValues(alpha: 0.6),
                        ),
                        overflow: TextOverflow.ellipsis,
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 12),
                ElevatedButton.icon(
                  icon: const Icon(Icons.refresh, size: 18),
                  label: const Text("Refresh All"),
                  onPressed: _loadAllData,
                ),
              ],
            ),
            const SizedBox(height: 16),

            // Tab Views Container (controlled via Level-3 Sidebar Navigation)
            Expanded(
              child: TabBarView(
                controller: _tabController,
                physics: const NeverScrollableScrollPhysics(),
                children: [
                  _buildLocalUsersTab(isDark, primaryColor),
                  _buildLDAPTab(isDark, primaryColor),
                  _buildOIDCTab(isDark, primaryColor),
                  _buildAuditLogsTab(isDark, primaryColor),
                  _buildComplianceHubTab(isDark, primaryColor),
                  _buildOWASPDashboardTab(isDark, primaryColor),
                  _buildGitCredentialsTab(isDark, primaryColor),
                  _buildPraetorianSecretsTab(isDark, primaryColor),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}
