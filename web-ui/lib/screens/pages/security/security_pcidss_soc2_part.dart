part of '../security_page.dart';

extension _SecurityPCIDSSSOC2Ext on _SecurityPageState {
  Widget _buildUniversalRemediationStrip(bool isDark, String standardKey) {
    final isAdmin = widget.state.currentUser == null ||
        widget.state.currentUser!.role.toLowerCase() == 'admin';
    return Container(
      margin: const EdgeInsets.only(bottom: 12),
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
      decoration: BoxDecoration(
        color: const Color(0xFF8B5CF6).withValues(alpha: isDark ? 0.14 : 0.08),
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: const Color(0xFF8B5CF6).withValues(alpha: 0.35)),
      ),
      child: Row(
        children: [
          const Icon(Icons.auto_fix_high, color: Color(0xFF8B5CF6), size: 18),
          const SizedBox(width: 10),
          Expanded(
            child: Text(
              'Extended Compliance Pack active — Apply safe 1-click hardening for $standardKey (MFA, lockout, Caddy WAF enforce, Gatekeeper Cosign, SIEM & encrypted backups).',
              style: const TextStyle(fontSize: 12),
            ),
          ),
          const SizedBox(width: 10),
          FilledButton.icon(
            style: FilledButton.styleFrom(backgroundColor: const Color(0xFF8B5CF6)),
            onPressed: (!isAdmin || _universalRemediating)
                ? null
                : () => _confirmAndRunUniversalRemediation(standardKey),
            icon: _universalRemediating
                ? const SizedBox(
                    width: 14,
                    height: 14,
                    child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white),
                  )
                : const Icon(Icons.bolt, size: 16),
            label: Text('Remediate $standardKey'),
          ),
        ],
      ),
    );
  }

  Future<void> _confirmAndRunUniversalRemediation(String standard, {String controlId = ''}) async {
    final label = controlId.isNotEmpty ? controlId : standard;
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Row(
          children: [
            const Icon(Icons.auto_fix_high, color: Color(0xFF8B5CF6)),
            const SizedBox(width: 8),
            Expanded(child: Text('1-Click Auto-Remediation: $label')),
          ],
        ),
        content: const Text(
          'Gubernator will apply safe, auditable, idempotent hardening policies (SecurityConfig MFA/lockout, Caddy WAF enforce + headers + rate limit, Gatekeeper signatures + Critical CVE gate, SIEM forwarding, and encrypted daily backup policy). Continue?',
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          FilledButton.icon(
            style: FilledButton.styleFrom(backgroundColor: const Color(0xFF8B5CF6)),
            onPressed: () => Navigator.pop(ctx, true),
            icon: const Icon(Icons.bolt, size: 16),
            label: const Text('Apply Remediation'),
          ),
        ],
      ),
    );
    if (ok == true) {
      await _runUniversalRemediation(standard, controlId: controlId);
    }
  }

  Widget _buildPCIDSSDashboardTab(bool isDark, Color primaryColor) {
    if (_pcidssLoading && _pcidssSummary == null) {
      return const Center(child: CircularProgressIndicator());
    }
    final summary = _pcidssSummary;
    if (summary == null) {
      return Center(
        child: FilledButton.icon(
          onPressed: _loadPCIDSSStatus,
          icon: const Icon(Icons.refresh),
          label: const Text('Load PCI-DSS v4.0 Assessment'),
        ),
      );
    }

    final filtered = summary.controls.where((c) {
      if (_pcidssStatusFilter == 'ALL') return true;
      if (_pcidssStatusFilter == 'ISSUES') return c.status != 'COMPLIANT';
      return c.status == _pcidssStatusFilter;
    }).toList();

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        // KPI header
        Container(
          padding: const EdgeInsets.all(16),
          decoration: BoxDecoration(
            color: isDark ? const Color(0xFF1E293B) : Colors.white,
            borderRadius: BorderRadius.circular(12),
            border: Border.all(color: Theme.of(context).dividerColor),
          ),
          child: Row(
            children: [
              _packScoreBadge(summary.overallScore, summary.postureGrade, const Color(0xFFEC4899)),
              const SizedBox(width: 16),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      'PCI-DSS v4.0 — Readiness: ${summary.readiness}',
                      style: const TextStyle(fontSize: 16, fontWeight: FontWeight.bold),
                    ),
                    const SizedBox(height: 4),
                    Text(
                      '${summary.compliantCount} Compliant · ${summary.partialCount} Partial · ${summary.nonCompliantCount} Non-Compliant (${summary.totalControls} requirements)',
                      style: TextStyle(fontSize: 12, color: Theme.of(context).colorScheme.onSurface.withValues(alpha: 0.65)),
                    ),
                  ],
                ),
              ),
              OutlinedButton.icon(
                icon: const Icon(Icons.download, size: 15),
                label: const Text('Markdown'),
                onPressed: () => html.window.open('/api/security/pcidss/report?format=md', '_blank'),
              ),
              const SizedBox(width: 6),
              OutlinedButton.icon(
                icon: const Icon(Icons.data_object, size: 15),
                label: const Text('JSON'),
                onPressed: () => html.window.open('/api/security/pcidss/report?format=json', '_blank'),
              ),
              const SizedBox(width: 6),
              IconButton(
                tooltip: 'Refresh PCI-DSS v4.0',
                icon: const Icon(Icons.refresh),
                onPressed: _loadPCIDSSStatus,
              ),
            ],
          ),
        ),
        const SizedBox(height: 10),
        // Filter chips
        Wrap(
          spacing: 8,
          children: ['ALL', 'ISSUES', 'COMPLIANT', 'PARTIAL', 'NON_COMPLIANT'].map((f) {
            final selected = _pcidssStatusFilter == f;
            return ChoiceChip(
              label: Text(f),
              selected: selected,
              onSelected: (_) => _updateState(() => _pcidssStatusFilter = f),
            );
          }).toList(),
        ),
        const SizedBox(height: 10),
        Expanded(
          child: ListView.separated(
            itemCount: filtered.length,
            separatorBuilder: (_, _) => const SizedBox(height: 8),
            itemBuilder: (ctx, i) {
              final c = filtered[i];
              final color = _complianceStatusColor(c.status);
              return Card(
                elevation: 0,
                shape: RoundedRectangleBorder(
                  borderRadius: BorderRadius.circular(10),
                  side: BorderSide(color: Theme.of(context).dividerColor),
                ),
                child: Padding(
                  padding: const EdgeInsets.all(14),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Container(
                        width: 66,
                        padding: const EdgeInsets.symmetric(vertical: 6),
                        decoration: BoxDecoration(
                          color: color.withValues(alpha: 0.14),
                          borderRadius: BorderRadius.circular(8),
                        ),
                        child: Column(
                          children: [
                            Text(c.requirement, style: TextStyle(fontWeight: FontWeight.bold, fontSize: 12, color: color)),
                            Text('${c.score.toStringAsFixed(0)}%', style: TextStyle(fontWeight: FontWeight.w800, fontSize: 13, color: color)),
                          ],
                        ),
                      ),
                      const SizedBox(width: 12),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(c.title, style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 13.5)),
                            const SizedBox(height: 2),
                            Text('${c.goal} · ${c.description}', style: TextStyle(fontSize: 11.5, color: Theme.of(context).colorScheme.onSurface.withValues(alpha: 0.65))),
                            const SizedBox(height: 6),
                            Text('Evidence: ${c.evidence}', style: const TextStyle(fontSize: 11.5, fontFamily: 'monospace')),
                            if (c.status != 'COMPLIANT') ...[
                              const SizedBox(height: 3),
                              Text('Remediation: ${c.remediation}', style: TextStyle(fontSize: 11.5, color: Colors.amber.shade700)),
                            ],
                          ],
                        ),
                      ),
                      if (c.autoRemediable && c.status != 'COMPLIANT') ...[
                        const SizedBox(width: 8),
                        FilledButton.tonalIcon(
                          icon: const Icon(Icons.bolt, size: 14),
                          label: const Text('Fix'),
                          onPressed: _universalRemediating
                              ? null
                              : () => _confirmAndRunUniversalRemediation('PCIDSS', controlId: c.id),
                        ),
                      ],
                    ],
                  ),
                ),
              );
            },
          ),
        ),
      ],
    );
  }

  Widget _buildSOC2DashboardTab(bool isDark, Color primaryColor) {
    if (_soc2Loading && _soc2Summary == null) {
      return const Center(child: CircularProgressIndicator());
    }
    final summary = _soc2Summary;
    if (summary == null) {
      return Center(
        child: FilledButton.icon(
          onPressed: _loadSOC2Status,
          icon: const Icon(Icons.refresh),
          label: const Text('Load SOC 2 Type II Assessment'),
        ),
      );
    }

    final filtered = summary.controls.where((c) {
      if (_soc2CategoryFilter != 'ALL' && c.category != _soc2CategoryFilter) return false;
      if (_soc2StatusFilter == 'ISSUES') return c.status != 'COMPLIANT';
      if (_soc2StatusFilter != 'ALL' && c.status != _soc2StatusFilter) return false;
      return true;
    }).toList();

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Container(
          padding: const EdgeInsets.all(16),
          decoration: BoxDecoration(
            color: isDark ? const Color(0xFF1E293B) : Colors.white,
            borderRadius: BorderRadius.circular(12),
            border: Border.all(color: Theme.of(context).dividerColor),
          ),
          child: Row(
            children: [
              _packScoreBadge(summary.overallScore, summary.postureGrade, const Color(0xFF0EA5E9)),
              const SizedBox(width: 16),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      'AICPA SOC 2 Type II — Readiness: ${summary.readiness}',
                      style: const TextStyle(fontSize: 16, fontWeight: FontWeight.bold),
                    ),
                    const SizedBox(height: 4),
                    Wrap(
                      spacing: 12,
                      children: [
                        Text('Security: ${summary.securityScore.toStringAsFixed(0)}%', style: const TextStyle(fontSize: 11.5)),
                        Text('Availability: ${summary.availabilityScore.toStringAsFixed(0)}%', style: const TextStyle(fontSize: 11.5)),
                        Text('Processing: ${summary.processingScore.toStringAsFixed(0)}%', style: const TextStyle(fontSize: 11.5)),
                        Text('Confidentiality: ${summary.confidentialityScore.toStringAsFixed(0)}%', style: const TextStyle(fontSize: 11.5)),
                        Text('Privacy: ${summary.privacyScore.toStringAsFixed(0)}%', style: const TextStyle(fontSize: 11.5)),
                      ],
                    ),
                  ],
                ),
              ),
              OutlinedButton.icon(
                icon: const Icon(Icons.download, size: 15),
                label: const Text('Markdown'),
                onPressed: () => html.window.open('/api/security/soc2/report?format=md', '_blank'),
              ),
              const SizedBox(width: 6),
              OutlinedButton.icon(
                icon: const Icon(Icons.data_object, size: 15),
                label: const Text('JSON'),
                onPressed: () => html.window.open('/api/security/soc2/report?format=json', '_blank'),
              ),
              const SizedBox(width: 6),
              IconButton(
                tooltip: 'Refresh SOC 2 Type II',
                icon: const Icon(Icons.refresh),
                onPressed: _loadSOC2Status,
              ),
            ],
          ),
        ),
        const SizedBox(height: 10),
        Wrap(
          spacing: 8,
          runSpacing: 6,
          children: [
            ...['ALL', 'Security', 'Availability', 'Processing Integrity', 'Confidentiality', 'Privacy'].map((cat) {
              return ChoiceChip(
                label: Text(cat),
                selected: _soc2CategoryFilter == cat,
                onSelected: (_) => _updateState(() => _soc2CategoryFilter = cat),
              );
            }),
            const SizedBox(width: 8),
            ChoiceChip(
              label: const Text('Issues Only'),
              selected: _soc2StatusFilter == 'ISSUES',
              onSelected: (v) => _updateState(() => _soc2StatusFilter = v ? 'ISSUES' : 'ALL'),
            ),
          ],
        ),
        const SizedBox(height: 10),
        Expanded(
          child: ListView.separated(
            itemCount: filtered.length,
            separatorBuilder: (_, _) => const SizedBox(height: 8),
            itemBuilder: (ctx, i) {
              final c = filtered[i];
              final color = _complianceStatusColor(c.status);
              return Card(
                elevation: 0,
                shape: RoundedRectangleBorder(
                  borderRadius: BorderRadius.circular(10),
                  side: BorderSide(color: Theme.of(context).dividerColor),
                ),
                child: Padding(
                  padding: const EdgeInsets.all(14),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Container(
                        width: 66,
                        padding: const EdgeInsets.symmetric(vertical: 6),
                        decoration: BoxDecoration(
                          color: color.withValues(alpha: 0.14),
                          borderRadius: BorderRadius.circular(8),
                        ),
                        child: Column(
                          children: [
                            Text(c.criteria, style: TextStyle(fontWeight: FontWeight.bold, fontSize: 12, color: color)),
                            Text('${c.score.toStringAsFixed(0)}%', style: TextStyle(fontWeight: FontWeight.w800, fontSize: 13, color: color)),
                          ],
                        ),
                      ),
                      const SizedBox(width: 12),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text('${c.category} · ${c.title}', style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 13.5)),
                            const SizedBox(height: 2),
                            Text(c.description, style: TextStyle(fontSize: 11.5, color: Theme.of(context).colorScheme.onSurface.withValues(alpha: 0.65))),
                            const SizedBox(height: 6),
                            Text('Evidence: ${c.evidence}', style: const TextStyle(fontSize: 11.5, fontFamily: 'monospace')),
                            if (c.status != 'COMPLIANT') ...[
                              const SizedBox(height: 3),
                              Text('Remediation: ${c.remediation}', style: TextStyle(fontSize: 11.5, color: Colors.amber.shade700)),
                            ],
                          ],
                        ),
                      ),
                      if (c.autoRemediable && c.status != 'COMPLIANT') ...[
                        const SizedBox(width: 8),
                        FilledButton.tonalIcon(
                          icon: const Icon(Icons.bolt, size: 14),
                          label: const Text('Fix'),
                          onPressed: _universalRemediating
                              ? null
                              : () => _confirmAndRunUniversalRemediation('SOC2', controlId: c.id),
                        ),
                      ],
                    ],
                  ),
                ),
              );
            },
          ),
        ),
      ],
    );
  }

  Widget _packScoreBadge(double score, String grade, Color accent) {
    return Container(
      width: 68,
      height: 68,
      decoration: BoxDecoration(
        color: accent.withValues(alpha: 0.14),
        borderRadius: BorderRadius.circular(14),
        border: Border.all(color: accent.withValues(alpha: 0.45), width: 1.5),
      ),
      child: Column(
        mainAxisAlignment: MainAxisAlignment.center,
        children: [
          Text(grade, style: TextStyle(fontSize: 22, fontWeight: FontWeight.w900, color: accent)),
          Text('${score.toStringAsFixed(0)}%', style: TextStyle(fontSize: 11, fontWeight: FontWeight.bold, color: accent)),
        ],
      ),
    );
  }

  Color _complianceStatusColor(String status) {
    switch (status) {
      case 'COMPLIANT':
        return const Color(0xFF10B981);
      case 'PARTIAL':
        return Colors.orange;
      default:
        return Colors.redAccent;
    }
  }
}
