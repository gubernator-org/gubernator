part of '../api_service.dart';

class ImageComplianceApi {
  static Map<String, String> get authHeaders => ApiService.authHeaders;
  static String? get authToken => ApiService.authToken;
  static set authToken(String? token) => ApiService.authToken = token;

  // ── Image Security & SBOM API Methods ──────────────────────────────────────

  /// Fetches all image vulnerability scans and cluster security summary.
  static Future<Map<String, dynamic>> fetchImageScans() async {
    final response = await http.get(Uri.parse('/api/security/scans'), headers: authHeaders);
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      final scans = (data['scans'] as List? ?? [])
          .map((e) => ImageScanModel.fromJson(e))
          .toList();
      final summary = data['summary'] != null ? SecuritySummaryModel.fromJson(data['summary']) : SecuritySummaryModel();
      return {
        'scans': scans,
        'summary': summary,
      };
    }
    throw Exception('Failed to fetch security scans: ${response.statusCode}');
  }

  /// Fetches details and CVEs for a specific scan ID.
  static Future<Map<String, dynamic>> fetchScanDetails(String scanId) async {
    final response = await http.get(Uri.parse('/api/security/scans/$scanId'), headers: authHeaders);
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      final scan = ImageScanModel.fromJson(data['scan']);
      final vulns = (data['vulnerabilities'] as List? ?? [])
          .map((e) => ImageVulnerabilityModel.fromJson(e))
          .toList();
      return {
        'scan': scan,
        'vulnerabilities': vulns,
      };
    }
    throw Exception('Failed to fetch scan details: ${response.statusCode}');
  }

  /// Triggers an immediate vulnerability scan for an image.
  static Future<Map<String, dynamic>> triggerImageScan(String image) async {
    final response = await http.post(
      Uri.parse('/api/security/scans/trigger'),
      headers: authHeaders,
      body: jsonEncode({'image': image}),
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      return {
        'scan': ImageScanModel.fromJson(data['scan']),
        'vulnerabilities': (data['vulnerabilities'] as List? ?? [])
            .map((e) => ImageVulnerabilityModel.fromJson(e))
            .toList(),
      };
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Scan failed');
  }

  /// Forces a complete re-scan and sync of all cluster images across all hosts.
  static Future<Map<String, dynamic>> syncAllImageScans() async {
    final response = await http.post(
      Uri.parse('/api/security/scans/sync-all'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      final scans = (data['scans'] as List? ?? [])
          .map((e) => ImageScanModel.fromJson(e))
          .toList();
      final summary = data['summary'] != null ? SecuritySummaryModel.fromJson(data['summary']) : SecuritySummaryModel();
      return {
        'scans': scans,
        'summary': summary,
      };
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Sync failed');
  }

  /// Fetches trusted public signing keys.
  static Future<List<TrustedKeyModel>> fetchTrustedKeys() async {
    final response = await http.get(Uri.parse('/api/security/keys'), headers: authHeaders);
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      final list = (data['keys'] as List? ?? [])
          .map((e) => TrustedKeyModel.fromJson(e))
          .toList();
      return list;
    }
    throw Exception('Failed to fetch trusted keys: ${response.statusCode}');
  }

  /// Generates a new Cosign ECDSA keypair.
  static Future<Map<String, dynamic>> generateTrustedKey(String name, {bool isDefault = false}) async {
    final response = await http.post(
      Uri.parse('/api/security/keys/generate'),
      headers: authHeaders,
      body: jsonEncode({'name': name, 'is_default': isDefault}),
    );
    if (response.statusCode == 200) {
      return jsonDecode(response.body);
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Keypair generation failed');
  }

  /// Saves or imports an existing public key.
  static Future<TrustedKeyModel> saveTrustedKey(String name, String pubPEM, {bool isDefault = false}) async {
    final response = await http.post(
      Uri.parse('/api/security/keys'),
      headers: authHeaders,
      body: jsonEncode({'name': name, 'public_key_pem': pubPEM, 'is_default': isDefault}),
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      return TrustedKeyModel.fromJson(data['key']);
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Failed to import key');
  }

  /// Deletes a trusted signing key.
  static Future<bool> deleteTrustedKey(String id) async {
    final response = await http.delete(Uri.parse('/api/security/keys/$id'), headers: authHeaders);
    return response.statusCode == 200;
  }

  /// Signs an image with an in-cluster key or manual private key.
  static Future<Map<String, dynamic>> signImage(
    String image, {
    String? keyId,
    String? privateKey,
    String signerName = 'Cluster Admin',
  }) async {
    final payload = <String, dynamic>{
      'image': image,
      'signer_name': signerName,
    };
    if (keyId != null && keyId.isNotEmpty) {
      payload['key_id'] = keyId;
    }
    if (privateKey != null && privateKey.isNotEmpty) {
      payload['private_key'] = privateKey;
    }

    final response = await http.post(
      Uri.parse('/api/security/sign'),
      headers: authHeaders,
      body: jsonEncode(payload),
    );
    if (response.statusCode == 200) {
      return jsonDecode(response.body);
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Image signing failed');
  }

  /// Revokes/removes the cryptographic signature from an image.
  static Future<bool> unsignImage(String image) async {
    final response = await http.post(
      Uri.parse('/api/security/unsign'),
      headers: authHeaders,
      body: jsonEncode({'image': image}),
    );
    if (response.statusCode == 200) {
      return true;
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Failed to revoke image signature');
  }

  /// Fetches cluster admission security policy.
  static Future<SecurityPolicyModel> fetchSecurityPolicy() async {
    final response = await http.get(Uri.parse('/api/security/policy'), headers: authHeaders);
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      return SecurityPolicyModel.fromJson(data['policy']);
    }
    throw Exception('Failed to fetch security policy: ${response.statusCode}');
  }

  /// Saves cluster admission security policy.
  static Future<SecurityPolicyModel> saveSecurityPolicy(SecurityPolicyModel policy) async {
    final response = await http.post(
      Uri.parse('/api/security/policy'),
      headers: authHeaders,
      body: jsonEncode(policy.toJson()),
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      return SecurityPolicyModel.fromJson(data['policy']);
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Failed to update policy');
  }

  /// Fetches suggested upgrade versions, affected stacks, and risk analysis for a container image.
  static Future<RemediationPreviewModel> fetchRemediationPreview(String image) async {
    final response = await http.get(
      Uri.parse('/api/security/remediate/preview?image=${Uri.encodeComponent(image)}'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      return RemediationPreviewModel.fromJson(data);
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Failed to fetch remediation preview');
  }

  /// Executes automated image upgrade in a stack with rollback protection and live step logs.
  static Future<RemediationResultModel> executeRemediation({
    required String stackId,
    required String currentImage,
    required String targetImage,
    bool autoRollback = true,
  }) async {
    final response = await http.post(
      Uri.parse('/api/security/remediate'),
      headers: authHeaders,
      body: jsonEncode({
        'stack_id': stackId,
        'current_image': currentImage,
        'target_image': targetImage,
        'auto_rollback': autoRollback,
      }),
    );
    final data = jsonDecode(response.body);
    return RemediationResultModel.fromJson(data);
  }

  /// Deletes a specific image scan report and its CVEs from cluster state.
  static Future<bool> deleteImageScan(String scanIdOrImage) async {
    final response = await http.delete(
      Uri.parse('/api/security/scans/${Uri.encodeComponent(scanIdOrImage)}'),
      headers: authHeaders,
    );
    return response.statusCode == 200;
  }

  /// Prunes all scan reports of images that are no longer used by any active stack.
  static Future<Map<String, dynamic>> pruneOrphanImageScans() async {
    final response = await http.post(
      Uri.parse('/api/security/scans/prune-orphans'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      final scans = (data['scans'] as List? ?? [])
          .map((e) => ImageScanModel.fromJson(e))
          .toList();
      final summary = data['summary'] != null ? SecuritySummaryModel.fromJson(data['summary']) : SecuritySummaryModel();
      return {
        'purged': data['purged'] ?? 0,
        'scans': scans,
        'summary': summary,
      };
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Prune failed');
  }

  // ─── Docker Host Images & Build Forge Services ────────────────────────────

  /// Fetches physical Docker images stored on cluster nodes.
  static Future<List<HostDockerImageModel>> fetchHostDockerImages({String node = 'all'}) async {
    final response = await http.get(
      Uri.parse('/api/images/host-list?node=${Uri.encodeComponent(node)}'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      final list = (data['images'] as List? ?? [])
          .map((e) => HostDockerImageModel.fromJson(e))
          .toList();
      return list;
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Failed to list host images');
  }

  /// Inspects layer history and reconstructed Dockerfile for a Docker image.
  static Future<ImageHistoryModel> fetchImageHistory(String image, {String node = 'manager'}) async {
    final response = await http.get(
      Uri.parse('/api/images/history?image=${Uri.encodeComponent(image)}&node=${Uri.encodeComponent(node)}'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      return ImageHistoryModel.fromJson(data);
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Failed to inspect image history');
  }

  /// Deletes a physical Docker image from a specific node or all cluster nodes.
  static Future<Map<String, dynamic>> deleteHostDockerImage(String image, {String node = 'all', bool force = false, bool purgeDb = true}) async {
    final response = await http.delete(
      Uri.parse('/api/images/host-delete?image=${Uri.encodeComponent(image)}&node=${Uri.encodeComponent(node)}&force=$force&purge_db=$purgeDb'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      return jsonDecode(response.body);
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Failed to delete image from host');
  }

  /// Prunes unused and dangling Docker images across cluster nodes to reclaim disk space.
  static Future<ImagePruneResultModel> pruneHostDockerImages({String node = 'all', bool allUnused = true}) async {
    final response = await http.post(
      Uri.parse('/api/images/prune'),
      headers: authHeaders,
      body: jsonEncode({
        'node': node,
        'all_unused': allUnused,
      }),
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      return ImagePruneResultModel.fromJson(data);
    }
    final err = jsonDecode(response.body);
    throw Exception(err['error'] ?? 'Failed to prune host images');
  }

  /// Builds a Docker image on a Centurion node from a Dockerfile in The Imperial Forge.
  static Future<ImageBuildResultModel> buildDockerImage({
    required String tag,
    required String dockerfile,
    String node = 'manager',
    Map<String, String>? buildArgs,
    bool noCache = false,
  }) async {
    final response = await http.post(
      Uri.parse('/api/images/build'),
      headers: authHeaders,
      body: jsonEncode({
        'tag': tag,
        'dockerfile': dockerfile,
        'node_id': node,
        'build_args': buildArgs ?? {},
        'no_cache': noCache,
      }),
    );
    final data = jsonDecode(response.body);
    if (response.statusCode == 200 || data['result'] != null) {
      return ImageBuildResultModel.fromJson(data['result'] ?? data);
    }
    final err = data['error'] ?? 'Build failed';
    throw Exception(err);
  }

  /// Distributes and loads a Docker image across Centurion cluster nodes.
  static Future<ImageDistributeResultModel> distributeDockerImage({
    required String image,
    String targetNode = 'all',
  }) async {
    final response = await http.post(
      Uri.parse('/api/images/distribute'),
      headers: authHeaders,
      body: jsonEncode({
        'image': image,
        'target_node': targetNode,
      }),
    );
    final data = jsonDecode(response.body);
    if (response.statusCode == 200 || data['result'] != null) {
      return ImageDistributeResultModel.fromJson(data['result'] ?? data);
    }
    final err = data['error'] ?? 'Distribution failed';
    throw Exception(err);
  }

  /// Fetches transparent GitHub adoption stats & release metrics.
  static Future<AdoptionStatsModel> fetchAdoptionStats({bool force = false}) async {
    final url = force ? '/api/system/adoption?force=true' : '/api/system/adoption';
    final response = await http.get(Uri.parse(url), headers: authHeaders);
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body);
      return AdoptionStatsModel.fromJson(data);
    }
    throw Exception('Failed to fetch adoption stats: ${response.statusCode}');
  }

  // ── Esquema Nacional de Seguridad (ENS RD 311/2022) ──────────────────────────

  /// Fetches Spanish ENS (RD 311/2022) compliance evaluation summary.
  static Future<ENSSummaryModel?> fetchENSStatus() async {
    final response = await http.get(
      Uri.parse('/api/security/ens/status'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      return ENSSummaryModel.fromJson(jsonDecode(response.body));
    }
    throw Exception('Failed to load ENS compliance status (HTTP ${response.statusCode})');
  }

  /// Downloads the technical ENS compliance and evidence report in Markdown or JSON.
  static Future<String?> fetchENSReport({String format = 'markdown'}) async {
    try {
      final response = await http.get(
        Uri.parse('/api/security/ens/report?format=$format'),
        headers: authHeaders,
      );
      if (response.statusCode == 200) {
        return response.body;
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// Fetches European NIS 2 Directive (EU 2022/2555) compliance evaluation summary.
  static Future<NIS2SummaryModel?> fetchNIS2Status() async {
    final response = await http.get(
      Uri.parse('/api/security/nis2/status'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      return NIS2SummaryModel.fromJson(jsonDecode(response.body));
    }
    throw Exception('Failed to load NIS 2 compliance status (HTTP ${response.statusCode})');
  }

  /// Downloads the technical NIS 2 compliance and evidence report in Markdown or JSON.
  static Future<String?> fetchNIS2Report({String format = 'markdown'}) async {
    try {
      final response = await http.get(
        Uri.parse('/api/security/nis2/report?format=$format'),
        headers: authHeaders,
      );
      if (response.statusCode == 200) {
        return response.body;
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// Fetches CIS Docker Benchmark v1.6.0 compliance assessment summary.
  static Future<CISDockerSummaryModel?> fetchCISDockerStatus() async {
    final response = await http.get(
      Uri.parse('/api/security/cis-docker/status'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      return CISDockerSummaryModel.fromJson(jsonDecode(response.body));
    }
    throw Exception('Failed to load CIS Docker Benchmark status (HTTP ${response.statusCode})');
  }

  /// Downloads the technical CIS Docker Benchmark compliance report in Markdown or JSON.
  static Future<String?> fetchCISDockerReport({String format = 'markdown'}) async {
    try {
      final response = await http.get(
        Uri.parse('/api/security/cis-docker/report?format=$format'),
        headers: authHeaders,
      );
      if (response.statusCode == 200) {
        return response.body;
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// Fetches ISO/IEC 27001:2022 Annex A compliance evaluation.
  static Future<ISO27001SummaryModel?> fetchISO27001Status() async {
    final response = await http.get(
      Uri.parse('/api/security/iso27001/status'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      return ISO27001SummaryModel.fromJson(jsonDecode(response.body));
    }
    throw Exception('Failed to load ISO/IEC 27001 compliance status (HTTP ${response.statusCode})');
  }

  /// Downloads the formal ISO/IEC 27001 Statement of Applicability audit report.
  static Future<String?> fetchISO27001Report({String format = 'text'}) async {
    try {
      final response = await http.get(
        Uri.parse('/api/security/iso27001/report?format=$format'),
        headers: authHeaders,
      );
      if (response.statusCode == 200) {
        return response.body;
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// Fetches cluster compliance status against EU DORA (Regulation 2022/2554).
  static Future<DORASummaryModel?> fetchDORAStatus() async {
    final response = await http.get(
      Uri.parse('/api/security/dora/status'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      return DORASummaryModel.fromJson(jsonDecode(response.body));
    }
    throw Exception('Failed to load EU DORA compliance status (HTTP ${response.statusCode})');
  }

  /// Downloads the technical DORA operational resilience audit report.
  static Future<String?> fetchDORAReport({String format = 'markdown'}) async {
    try {
      final response = await http.get(
        Uri.parse('/api/security/dora/report?format=$format'),
        headers: authHeaders,
      );
      if (response.statusCode == 200) {
        return response.body;
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// Fetches the unified Continuous Compliance Overview across all 5 regulatory frameworks.
  static Future<ComplianceOverviewModel?> fetchComplianceOverview() async {
    try {
      final response = await http.get(
        Uri.parse('/api/security/compliance/overview'),
        headers: authHeaders,
      );
      if (response.statusCode == 200) {
        return ComplianceOverviewModel.fromJson(jsonDecode(response.body));
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// Triggers an immediate, cluster-wide re-evaluation across all 6 regulatory frameworks.
  static Future<ComplianceOverviewModel?> evaluateAllCompliance() async {
    try {
      final response = await http.post(
        Uri.parse('/api/security/compliance/evaluate-all'),
        headers: authHeaders,
      );
      if (response.statusCode == 200) {
        return ComplianceOverviewModel.fromJson(jsonDecode(response.body));
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// Fetches OWASP Security Suite compliance evaluation (Top 10 Web, API, ASVS L2, Docker & LLM).
  static Future<OWASPSummaryModel?> fetchOWASPStatus() async {
    try {
      final response = await http.get(Uri.parse('/api/security/owasp/status'), headers: authHeaders);
      if (response.statusCode == 200) {
        return OWASPSummaryModel.fromJson(jsonDecode(response.body));
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// Downloads the OWASP Security Suite compliance report in Markdown or JSON.
  static Future<String?> fetchOWASPReport({String format = 'markdown'}) async {
    try {
      final response = await http.get(
        Uri.parse('/api/security/owasp/report?format=$format'),
        headers: authHeaders,
      );
      if (response.statusCode == 200) return response.body;
      return null;
    } catch (_) {
      return null;
    }
  }

  /// Fetches recent OWASP WSTG active DAST scan reports.
  static Future<List<OWASPDASTResultModel>> fetchOWASPDASTHistory() async {
    try {
      final response = await http.get(Uri.parse('/api/security/owasp/dast/history'), headers: authHeaders);
      if (response.statusCode == 200) {
        final decoded = jsonDecode(response.body);
        if (decoded is List) {
          return decoded.map((e) => OWASPDASTResultModel.fromJson(e)).toList();
        }
      }
      return [];
    } catch (_) {
      return [];
    }
  }

  /// Executes a controlled OWASP WSTG active DAST scan (with optional WAF probes & ZAP Baseline).
  static Future<OWASPDASTResultModel> runOWASPDASTScan({
    required String targetUrl,
    bool probeWaf = true,
    bool includeZap = false,
  }) async {
    final response = await http.post(
      Uri.parse('/api/security/owasp/dast/scan'),
      headers: authHeaders,
      body: jsonEncode({
        'target_url': targetUrl,
        'probe_waf': probeWaf,
        'include_zap': includeZap,
      }),
    );
    if (response.statusCode == 200) {
      return OWASPDASTResultModel.fromJson(jsonDecode(response.body));
    }
    throw Exception('OWASP DAST scan failed: ${response.body}');
  }

  /// Statically audits a docker-compose.yml against OWASP Docker Security Top 10 (D01-D10).
  static Future<OWASPComposeLintResultModel> lintComposeOWASP(String composeYaml) async {
    final response = await http.post(
      Uri.parse('/api/security/owasp/compose-lint'),
      headers: authHeaders,
      body: jsonEncode({'compose_yaml': composeYaml}),
    );
    if (response.statusCode == 200) {
      return OWASPComposeLintResultModel.fromJson(jsonDecode(response.body));
    }
    throw Exception('OWASP Compose lint failed: ${response.body}');
  }

  /// Applies a 1-click cluster auto-remediation for a specific OWASP control.
  static Future<OWASPRemediationResultModel> remediateOWASPControl(String controlId) async {
    final response = await http.post(
      Uri.parse('/api/security/owasp/remediate/$controlId'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      return OWASPRemediationResultModel.fromJson(jsonDecode(response.body));
    }
    throw Exception('OWASP remediation failed: ${response.body}');
  }

  /// Applies all safe, non-disruptive OWASP cluster remediations in 1 click.
  static Future<OWASPRemediationResultModel> remediateAllSafeOWASP() async {
    final response = await http.post(
      Uri.parse('/api/security/owasp/remediate-all'),
      headers: authHeaders,
    );
    if (response.statusCode == 200) {
      return OWASPRemediationResultModel.fromJson(jsonDecode(response.body));
    }
    throw Exception('OWASP bulk remediation failed: ${response.body}');
  }

  /// Automatically hardens a docker-compose.yml manifest against OWASP Docker Top 10.
  static Future<OWASPComposeHardenResultModel> hardenComposeOWASP(String composeYaml) async {
    final response = await http.post(
      Uri.parse('/api/security/owasp/compose-harden'),
      headers: authHeaders,
      body: jsonEncode({'compose_yaml': composeYaml}),
    );
    if (response.statusCode == 200) {
      return OWASPComposeHardenResultModel.fromJson(jsonDecode(response.body));
    }
    throw Exception('OWASP Compose hardening failed: ${response.body}');
  }

  // ─────────────────────────────────────────────────────────────
  // Registries, Credentials & Image Transfer (Upload/Export/Pull/Push)
  // ─────────────────────────────────────────────────────────────

  static Future<List<RegistryCredentialModel>> fetchRegistries() async {
    final response = await http.get(Uri.parse('/api/registries'), headers: authHeaders);
    if (response.statusCode == 200) {
      final list = jsonDecode(response.body) as List;
      return list.map((e) => RegistryCredentialModel.fromJson(e as Map<String, dynamic>)).toList();
    }
    return [];
  }

  static Future<Map<String, dynamic>> createRegistry({
    required String name,
    required String registryUrl,
    required String provider,
    String username = '',
    String secret = '',
    bool insecureHttp = false,
    bool isDefault = false,
  }) async {
    final response = await http.post(
      Uri.parse('/api/registries'),
      headers: authHeaders,
      body: jsonEncode({
        'name': name,
        'registry_url': registryUrl,
        'provider': provider,
        'username': username,
        'secret': secret,
        'insecure_http': insecureHttp,
        'is_default': isDefault,
      }),
    );
    final body = jsonDecode(response.body) as Map<String, dynamic>;
    body['_statusCode'] = response.statusCode;
    return body;
  }

  static Future<bool> deleteRegistry(String idOrName) async {
    final response = await http.delete(Uri.parse('/api/registries/$idOrName'), headers: authHeaders);
    return response.statusCode == 200;
  }

  static Future<Map<String, dynamic>> testRegistry(String idOrName) async {
    final response = await http.post(Uri.parse('/api/registries/$idOrName/test'), headers: authHeaders);
    return jsonDecode(response.body) as Map<String, dynamic>;
  }

  static Future<Map<String, dynamic>> testRegistryRaw({
    required String registryUrl,
    String username = '',
    String secret = '',
    bool insecureHttp = false,
  }) async {
    final response = await http.post(
      Uri.parse('/api/registries/test'),
      headers: authHeaders,
      body: jsonEncode({
        'registry_url': registryUrl,
        'username': username,
        'secret': secret,
        'insecure_http': insecureHttp,
      }),
    );
    return jsonDecode(response.body) as Map<String, dynamic>;
  }

  static Future<Map<String, dynamic>> syncRegistryToCluster(String idOrName, {String node = 'all'}) async {
    final response = await http.post(
      Uri.parse('/api/registries/$idOrName/sync'),
      headers: authHeaders,
      body: jsonEncode({'node': node}),
    );
    return jsonDecode(response.body) as Map<String, dynamic>;
  }

  static Future<List<RegistryCatalogEntryModel>> fetchRegistryCatalog(String idOrName) async {
    final response = await http.get(Uri.parse('/api/registries/$idOrName/catalog'), headers: authHeaders);
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body) as Map<String, dynamic>;
      return (data['repositories'] as List? ?? [])
          .map((e) => RegistryCatalogEntryModel.fromJson(e as Map<String, dynamic>))
          .toList();
    }
    throw Exception('Catalog error (${response.statusCode}): ${response.body}');
  }

  static Future<Map<String, dynamic>> deployLocalRegistry({String domain = 'registry.gbnt.local'}) async {
    final response = await http.post(
      Uri.parse('/api/registries/deploy-local'),
      headers: authHeaders,
      body: jsonEncode({'domain': domain}),
    );
    final body = jsonDecode(response.body) as Map<String, dynamic>;
    body['_statusCode'] = response.statusCode;
    return body;
  }

  static Future<ImageTransferResultModel> pullRegistryImage({
    required String image,
    String registryId = '',
    String nodeId = 'manager',
  }) async {
    final response = await http.post(
      Uri.parse('/api/images/pull'),
      headers: authHeaders,
      body: jsonEncode({'image': image, 'registry_id': registryId, 'node_id': nodeId}),
    );
    final data = jsonDecode(response.body) as Map<String, dynamic>;
    if (response.statusCode == 200) {
      return ImageTransferResultModel.fromJson(data);
    }
    throw Exception(data['error']?.toString() ?? 'Pull failed (${response.statusCode})');
  }

  static Future<ImageTransferResultModel> pushRegistryImage({
    required String sourceImage,
    String targetImage = '',
    String registryId = '',
    String nodeId = 'manager',
  }) async {
    final response = await http.post(
      Uri.parse('/api/images/push'),
      headers: authHeaders,
      body: jsonEncode({
        'source_image': sourceImage,
        'target_image': targetImage,
        'registry_id': registryId,
        'node_id': nodeId,
      }),
    );
    final data = jsonDecode(response.body) as Map<String, dynamic>;
    if (response.statusCode == 200) {
      return ImageTransferResultModel.fromJson(data);
    }
    throw Exception(data['error']?.toString() ?? 'Push failed (${response.statusCode})');
  }

  static String exportImageUrl(String image, {String node = 'manager'}) {
    return '/api/images/export?image=${Uri.encodeQueryComponent(image)}&node=${Uri.encodeQueryComponent(node)}';
  }
}
