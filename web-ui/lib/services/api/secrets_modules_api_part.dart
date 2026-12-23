part of '../api_service.dart';

extension SecretsModulesApi on ApiService {
  /// Fetches live optional cluster module flags and runtime readiness.
  static Future<ClusterModulesState> fetchClusterModules() async {
    final response = await http.get(
      Uri.parse('/api/modules'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      return ClusterModulesState.fromJson(jsonDecode(response.body) as Map<String, dynamic>);
    }
    throw Exception('Failed to load cluster modules: ${response.statusCode}');
  }

  /// Toggles an optional cluster module ('secrets' or 'ha').
  static Future<ClusterModulesState> toggleClusterModule(String moduleId, bool enabled) async {
    final response = await http.post(
      Uri.parse('/api/modules/$moduleId/toggle'),
      headers: ApiService.authHeaders,
      body: jsonEncode({'enabled': enabled}),
    );
    if (response.statusCode == 200) {
      return ClusterModulesState.fromJson(jsonDecode(response.body) as Map<String, dynamic>);
    }
    String message = 'Failed to update module $moduleId (${response.statusCode})';
    try {
      final err = jsonDecode(response.body) as Map<String, dynamic>;
      if (err['error'] != null) message = err['error'].toString();
    } catch (_) {}
    throw Exception(message);
  }

  /// Lists metadata for stored Praetorian secrets (never plaintext values).
  static Future<List<PraetorianSecret>> listPraetorianSecrets({String? scope}) async {
    final uri = (scope != null && scope.isNotEmpty && scope != 'all')
        ? Uri.parse('/api/secrets?scope=${Uri.encodeQueryComponent(scope)}')
        : Uri.parse('/api/secrets');
    final response = await http.get(uri, headers: ApiService.authHeaders);
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body) as Map<String, dynamic>;
      final list = data['secrets'] as List? ?? [];
      return list.map((e) => PraetorianSecret.fromJson(e as Map<String, dynamic>)).toList();
    }
    throw Exception('Failed to list secrets: ${response.statusCode}');
  }

  /// Creates or rotates an encrypted Praetorian secret.
  static Future<PraetorianSecret> upsertPraetorianSecret({
    required String name,
    required String value,
    String description = '',
    String scope = 'global',
  }) async {
    final response = await http.post(
      Uri.parse('/api/secrets'),
      headers: ApiService.authHeaders,
      body: jsonEncode({
        'name': name,
        'value': value,
        'description': description,
        'scope': scope,
      }),
    );
    if (response.statusCode == 200) {
      return PraetorianSecret.fromJson(jsonDecode(response.body) as Map<String, dynamic>);
    }
    String message = 'Failed to save secret (${response.statusCode})';
    try {
      final err = jsonDecode(response.body) as Map<String, dynamic>;
      if (err['error'] != null) message = err['error'].toString();
    } catch (_) {}
    throw Exception(message);
  }

  /// Deletes a Praetorian secret by ID or name.
  static Future<void> deletePraetorianSecret(String idOrName) async {
    final response = await http.delete(
      Uri.parse('/api/secrets/${Uri.encodeComponent(idOrName)}'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode != 200) {
      String message = 'Failed to delete secret (${response.statusCode})';
      try {
        final err = jsonDecode(response.body) as Map<String, dynamic>;
        if (err['error'] != null) message = err['error'].toString();
      } catch (_) {}
      throw Exception(message);
    }
  }

  /// Fetches OpenBao container health, DNS endpoint, and secret count.
  static Future<Map<String, dynamic>> getPraetorianVaultStatus() async {
    final response = await http.get(
      Uri.parse('/api/secrets/vault/status'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      return jsonDecode(response.body) as Map<String, dynamic>;
    }
    throw Exception('Failed to load OpenBao status: ${response.statusCode}');
  }

  /// Forces re-synchronization of all encrypted SQLite secrets into OpenBao.
  static Future<int> syncPraetorianVault() async {
    final response = await http.post(
      Uri.parse('/api/secrets/vault/sync'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body) as Map<String, dynamic>;
      return (data['synced'] as num?)?.toInt() ?? 0;
    }
    String message = 'Failed to sync OpenBao (${response.statusCode})';
    try {
      final err = jsonDecode(response.body) as Map<String, dynamic>;
      if (err['error'] != null) message = err['error'].toString();
    } catch (_) {}
    throw Exception(message);
  }

  /// Retrieves the OpenBao root token (admin-only).
  static Future<String> getPraetorianVaultToken() async {
    final response = await http.get(
      Uri.parse('/api/secrets/vault/token'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body) as Map<String, dynamic>;
      return data['token']?.toString() ?? '';
    }
    String message = 'Failed to fetch OpenBao token (${response.statusCode})';
    try {
      final err = jsonDecode(response.body) as Map<String, dynamic>;
      if (err['error'] != null) message = err['error'].toString();
    } catch (_) {}
    throw Exception(message);
  }

  /// Fetches live PCI-DSS v4.0 compliance posture.
  static Future<PCIDSSSummaryModel> fetchPCIDSSStatus() async {
    final response = await http.get(
      Uri.parse('/api/security/pcidss/status'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      return PCIDSSSummaryModel.fromJson(jsonDecode(response.body) as Map<String, dynamic>);
    }
    throw Exception('Failed to load PCI-DSS v4.0 status: ${response.statusCode}');
  }

  /// Fetches live AICPA SOC 2 Type II readiness posture.
  static Future<SOC2SummaryModel> fetchSOC2Status() async {
    final response = await http.get(
      Uri.parse('/api/security/soc2/status'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      return SOC2SummaryModel.fromJson(jsonDecode(response.body) as Map<String, dynamic>);
    }
    throw Exception('Failed to load SOC 2 Type II status: ${response.statusCode}');
  }

  /// Executes 1-click auto-remediation across a standard or specific control.
  static Future<UniversalRemediationResultModel> remediateCompliance({
    required String standard,
    String controlId = '',
  }) async {
    final response = await http.post(
      Uri.parse('/api/security/compliance/remediate'),
      headers: ApiService.authHeaders,
      body: jsonEncode({'standard': standard, 'control_id': controlId}),
    );
    if (response.statusCode == 200) {
      return UniversalRemediationResultModel.fromJson(jsonDecode(response.body) as Map<String, dynamic>);
    }
    String message = 'Failed to run remediation (${response.statusCode})';
    try {
      final err = jsonDecode(response.body) as Map<String, dynamic>;
      if (err['error'] != null) message = err['error'].toString();
    } catch (_) {}
    throw Exception(message);
  }

  /// Executes all safe 1-click auto-remediations across all compliance standards.
  static Future<UniversalRemediationResultModel> remediateComplianceAll() async {
    final response = await http.post(
      Uri.parse('/api/security/compliance/remediate-all'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      return UniversalRemediationResultModel.fromJson(jsonDecode(response.body) as Map<String, dynamic>);
    }
    String message = 'Failed to run global remediation (${response.statusCode})';
    try {
      final err = jsonDecode(response.body) as Map<String, dynamic>;
      if (err['error'] != null) message = err['error'].toString();
    } catch (_) {}
    throw Exception(message);
  }

  /// Fetches live The Senate (embedded Raft HA) status.
  static Future<HAStatusModel> fetchHAStatus() async {
    final response = await http.get(
      Uri.parse('/api/ha/status'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      return HAStatusModel.fromJson(jsonDecode(response.body) as Map<String, dynamic>);
    }
    throw Exception('Failed to load HA status: ${response.statusCode}');
  }

  static Future<HAStatusModel> _haPost(String path, {Map<String, dynamic>? body}) async {
    final response = await http.post(
      Uri.parse(path),
      headers: ApiService.authHeaders,
      body: body != null ? jsonEncode(body) : null,
    );
    if (response.statusCode == 200) {
      return HAStatusModel.fromJson(jsonDecode(response.body) as Map<String, dynamic>);
    }
    String message = 'HA operation failed (${response.statusCode})';
    try {
      final err = jsonDecode(response.body) as Map<String, dynamic>;
      if (err['error'] != null) message = err['error'].toString();
    } catch (_) {}
    throw Exception(message);
  }

  static Future<HAStatusModel> joinHAPeer(String nodeId, String raftAddr) =>
      _haPost('/api/ha/join', body: {'node_id': nodeId, 'raft_addr': raftAddr});

  static Future<HAStatusModel> promoteHANode(String nodeId) =>
      _haPost('/api/ha/promote/${Uri.encodeComponent(nodeId)}');

  static Future<HAStatusModel> demoteHANode(String nodeId) =>
      _haPost('/api/ha/demote/${Uri.encodeComponent(nodeId)}');

  static Future<HAStatusModel> triggerHAFailover() =>
      _haPost('/api/ha/failover');

  static Future<HAStatusModel> triggerHASnapshot() =>
      _haPost('/api/ha/snapshot');

  static Future<HAStatusModel> recoverHASingle() =>
      _haPost('/api/ha/recover-single');

  /// Reveals a secret's plaintext value (admin-only, audited).
  static Future<String> revealPraetorianSecret(String idOrName) async {
    final response = await http.get(
      Uri.parse('/api/secrets/${Uri.encodeComponent(idOrName)}/reveal'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body) as Map<String, dynamic>;
      return data['value']?.toString() ?? '';
    }
    String message = 'Failed to reveal secret (${response.statusCode})';
    try {
      final err = jsonDecode(response.body) as Map<String, dynamic>;
      if (err['error'] != null) message = err['error'].toString();
    } catch (_) {}
    throw Exception(message);
  }

  /// Rotates the OpenBao root token and restarts OpenBao if active.
  static Future<String> rotateVaultRootToken() async {
    final response = await http.post(
      Uri.parse('/api/secrets/vault/rotate-token'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body) as Map<String, dynamic>;
      return data['token']?.toString() ?? '';
    }
    String message = 'Failed to rotate root token (${response.statusCode})';
    try {
      final err = jsonDecode(response.body) as Map<String, dynamic>;
      if (err['error'] != null) message = err['error'].toString();
    } catch (_) {}
    throw Exception(message);
  }

  /// Imports secrets stored directly in OpenBao KV v2 into encrypted SQLite.
  static Future<int> importFromOpenBao() async {
    final response = await http.post(
      Uri.parse('/api/secrets/vault/import'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body) as Map<String, dynamic>;
      return (data['imported'] as num?)?.toInt() ?? 0;
    }
    String message = 'Failed to import from OpenBao (${response.statusCode})';
    try {
      final err = jsonDecode(response.body) as Map<String, dynamic>;
      if (err['error'] != null) message = err['error'].toString();
    } catch (_) {}
    throw Exception(message);
  }

  /// Lists scoped OpenBao access token metadata.
  static Future<List<VaultAccessTokenModel>> listVaultAccessTokens() async {
    final response = await http.get(
      Uri.parse('/api/secrets/tokens'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode == 200) {
      final data = jsonDecode(response.body) as Map<String, dynamic>;
      final list = data['tokens'] as List? ?? [];
      return list
          .whereType<Map<String, dynamic>>()
          .map(VaultAccessTokenModel.fromJson)
          .toList();
    }
    throw Exception('Failed to list access tokens: ${response.statusCode}');
  }

  /// Creates a new scoped OpenBao access token.
  static Future<Map<String, dynamic>> createVaultAccessToken({
    required String name,
    String scope = 'global',
    String policy = 'read-only',
    String ttl = '168h',
  }) async {
    final response = await http.post(
      Uri.parse('/api/secrets/tokens'),
      headers: ApiService.authHeaders,
      body: jsonEncode({
        'name': name,
        'scope': scope,
        'policy': policy,
        'ttl': ttl,
      }),
    );
    if (response.statusCode == 200) {
      return jsonDecode(response.body) as Map<String, dynamic>;
    }
    String message = 'Failed to create access token (${response.statusCode})';
    try {
      final err = jsonDecode(response.body) as Map<String, dynamic>;
      if (err['error'] != null) message = err['error'].toString();
    } catch (_) {}
    throw Exception(message);
  }

  /// Revokes and deletes a scoped OpenBao access token.
  static Future<void> revokeVaultAccessToken(String idOrName) async {
    final response = await http.delete(
      Uri.parse('/api/secrets/tokens/${Uri.encodeComponent(idOrName)}'),
      headers: ApiService.authHeaders,
    );
    if (response.statusCode != 200) {
      String message = 'Failed to revoke token (${response.statusCode})';
      try {
        final err = jsonDecode(response.body) as Map<String, dynamic>;
        if (err['error'] != null) message = err['error'].toString();
      } catch (_) {}
      throw Exception(message);
    }
  }
}
