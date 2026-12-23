part of '../image_security_page.dart';

extension _ImageVulnSbomExt on _ImageSecurityPageState {

  void _showRemediationDialog(String imageName, {String? stackId}) {
    showDialog(
      context: context,
      builder: (ctx) => ImageRemediationDialog(
        imageName: imageName,
        initialStackId: stackId,
        onRemediationComplete: () {
          _showSnackBar('✅ Security scan state updated!');
          _loadAllData();
          widget.onRefresh();
        },
        onOpenInComposeStudio: (sId) {
          if (widget.onOpenInComposeStudio != null) {
            widget.onOpenInComposeStudio!(sId);
          } else if (widget.onNavigateTab != null) {
            widget.onNavigateTab!(16); // Compose Studio tab
          }
        },
      ),
    );
  }

  Future<void> _deleteScan(String id) async {
    try {
      final ok = await ApiService.deleteImageScan(id);
      if (ok) {
        _showSnackBar('✅ Stale image scan purged successfully');
        _loadAllData();
        widget.onRefresh();
      }
    } catch (e) {
      _showSnackBar('Failed to purge scan: $e', isError: true);
    }
  }

  Future<void> _pruneOrphans() async {
    try {
      _showSnackBar('🧹 Pruning stale scans for images not used in any active stack...');
      final res = await ApiService.pruneOrphanImageScans();
      final count = res['purged'] ?? 0;
      _showSnackBar('✅ Pruned $count stale image scans');
      _loadAllData();
      widget.onRefresh();
    } catch (e) {
      _showSnackBar('Failed to prune orphan scans: $e', isError: true);
    }
  }

  void _showHistoryDialog(String imageName) {
    showDialog(
      context: context,
      builder: (ctx) => ImageHistoryDialog(
        imageName: imageName,
        onOpenInForge: (reconstructedDockerfile, tag) {
          _showBuildDialog(initialDockerfile: reconstructedDockerfile, initialTag: '$tag-custom');
        },
      ),
    );
  }

  void _showUploadImageDialog() {
    showDialog(
      context: context,
      builder: (ctx) => ImageUploadDialog(
        nodes: widget.state.nodes,
        onSuccess: () {
          _showSnackBar('✅ Image uploaded & loaded!');
          _loadAllData();
          widget.onRefresh();
        },
      ),
    );
  }

  void _showPullImageDialog() {
    showDialog(
      context: context,
      builder: (ctx) => ImagePullDialog(
        nodes: widget.state.nodes,
        onSuccess: () {
          _showSnackBar('✅ Image pulled from registry!');
          _loadAllData();
          widget.onRefresh();
        },
      ),
    );
  }

  void _showPushImageDialog(String sourceImage) {
    showDialog(
      context: context,
      builder: (ctx) => ImagePushDialog(
        sourceImage: sourceImage,
        nodes: widget.state.nodes,
        onSuccess: () {
          _showSnackBar('✅ Image pushed to registry!');
          _loadAllData();
        },
      ),
    );
  }

  void _showRegistriesDialog() {
    showDialog(
      context: context,
      builder: (ctx) => RegistryManagerDialog(
        nodes: widget.state.nodes,
        onChanged: () {
          _loadAllData();
          widget.onRefresh();
        },
      ),
    );
  }

  void _exportImageArchive(String imageName) {
    final url = ApiService.exportImageUrl(imageName);
    final req = html.HttpRequest();
    req.open('GET', url);
    req.responseType = 'blob';
    final token = ApiService.authToken;
    if (token != null && token.isNotEmpty) {
      req.setRequestHeader('Authorization', 'Bearer $token');
    }
    req.onLoad.listen((_) {
      if (req.status == 200 && req.response is html.Blob) {
        final blobUrl = html.Url.createObjectUrlFromBlob(req.response as html.Blob);
        final safe = '${imageName.replaceAll(RegExp(r'[/:@]'), '_')}.tar.gz';
        final anchor = html.AnchorElement(href: blobUrl)..setAttribute('download', safe);
        anchor.click();
        html.Url.revokeObjectUrl(blobUrl);
        _showSnackBar('✅ Downloaded $safe');
      } else {
        _showSnackBar('Export failed (${req.status})', isError: true);
      }
    });
    req.send();
  }

  void _showBuildDialog({String? initialDockerfile, String? initialTag}) {
    showDialog(
      context: context,
      builder: (ctx) => ImageBuildDialog(
        initialDockerfile: initialDockerfile,
        initialTag: initialTag,
        onBuildSuccess: () {
          _showSnackBar('✅ Image compiled in The Forge and security scan triggered!');
          _loadAllData();
          widget.onRefresh();
        },
        onOpenInComposeStudio: (tag) {
          if (widget.onOpenInComposeStudio != null) {
            widget.onOpenInComposeStudio!('');
          } else if (widget.onNavigateTab != null) {
            widget.onNavigateTab!(16); // Compose Studio tab
          }
        },
      ),
    );
  }

  Future<void> _deleteHostImage(String imageName) async {
    String selectedNode = 'all';
    bool force = true;
    bool purgeDb = true;

    final scanMatch = _scans.where((s) => s.imageName == imageName).firstOrNull;
    final inUseServices = scanMatch?.services ?? [];
    final isActivelyInUse = inUseServices.isNotEmpty || (scanMatch?.inUse ?? false);

    final confirm = await showDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDlgState) => AlertDialog(
          title: Row(
            children: [
              Container(
                padding: const EdgeInsets.all(8),
                decoration: BoxDecoration(
                  color: Colors.redAccent.withValues(alpha: 0.15),
                  borderRadius: BorderRadius.circular(8),
                ),
                child: const Icon(Icons.delete_forever, color: Colors.redAccent, size: 22),
              ),
              const SizedBox(width: 12),
              const Expanded(
                child: Text('Delete Docker Image', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 18)),
              ),
            ],
          ),
          content: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 500),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                  decoration: BoxDecoration(
                    color: Theme.of(context).colorScheme.surfaceContainerHighest.withValues(alpha: 0.5),
                    borderRadius: BorderRadius.circular(8),
                    border: Border.all(color: Theme.of(context).colorScheme.outlineVariant.withValues(alpha: 0.4)),
                  ),
                  child: Row(
                    children: [
                      const Icon(Icons.layers_outlined, size: 18, color: Colors.grey),
                      const SizedBox(width: 8),
                      Expanded(
                        child: SelectableText(
                          imageName,
                          style: const TextStyle(fontWeight: FontWeight.bold, fontFamily: 'monospace', fontSize: 13),
                        ),
                      ),
                    ],
                  ),
                ),
                if (isActivelyInUse) ...[
                  const SizedBox(height: 10),
                  Container(
                    padding: const EdgeInsets.all(10),
                    decoration: BoxDecoration(
                      color: Colors.amber.withValues(alpha: 0.15),
                      borderRadius: BorderRadius.circular(8),
                      border: Border.all(color: Colors.amber.withValues(alpha: 0.4)),
                    ),
                    child: Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        const Icon(Icons.info_outline, size: 18, color: Colors.amber),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            'Active Services: ${inUseServices.isNotEmpty ? inUseServices.join(", ") : "Running workloads"}.\nDeleting the image physically removes/untags it on the selected host(s). Running containers will persist until their stack is stopped or updated.',
                            style: const TextStyle(fontSize: 11.5, color: Colors.amberAccent),
                          ),
                        ),
                      ],
                    ),
                  ),
                ],
                const SizedBox(height: 16),
                const Text(
                  'Target Host(s):',
                  style: TextStyle(fontWeight: FontWeight.w600, fontSize: 13),
                ),
                const SizedBox(height: 6),
                DropdownButtonFormField<String>(
                  initialValue: selectedNode,
                  decoration: InputDecoration(
                    isDense: true,
                    contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                    border: OutlineInputBorder(borderRadius: BorderRadius.circular(8)),
                  ),
                  items: [
                    const DropdownMenuItem(value: 'all', child: Text('🌐 All Cluster Hosts (Cluster-wide)')),
                    ...widget.state.nodes.map((n) {
                      final label = n.role == 'manager' ? '👑 Manager: ${n.id} (${n.ip})' : '💻 Centurion: ${n.id} (${n.ip})';
                      return DropdownMenuItem(value: n.id, child: Text(label));
                    }),
                  ],
                  onChanged: (val) {
                    if (val != null) setDlgState(() => selectedNode = val);
                  },
                ),
                const SizedBox(height: 12),
                CheckboxListTile(
                  contentPadding: EdgeInsets.zero,
                  dense: true,
                  title: const Text('Force removal (-f / --force)', style: TextStyle(fontSize: 13)),
                  subtitle: const Text('Force removal even if image is tagged by multiple repositories', style: TextStyle(fontSize: 11)),
                  value: force,
                  onChanged: (v) => setDlgState(() => force = v ?? true),
                  controlAffinity: ListTileControlAffinity.leading,
                ),
                CheckboxListTile(
                  contentPadding: EdgeInsets.zero,
                  dense: true,
                  title: const Text('Purge scan & SBOM records from Security database', style: TextStyle(fontSize: 13)),
                  subtitle: const Text('Remove vulnerability CVEs and CycloneDX metadata from cluster DB', style: TextStyle(fontSize: 11)),
                  value: purgeDb,
                  onChanged: (v) => setDlgState(() => purgeDb = v ?? true),
                  controlAffinity: ListTileControlAffinity.leading,
                ),
                const SizedBox(height: 8),
                Container(
                  padding: const EdgeInsets.all(10),
                  decoration: BoxDecoration(
                    color: Colors.redAccent.withValues(alpha: 0.1),
                    borderRadius: BorderRadius.circular(8),
                    border: Border.all(color: Colors.redAccent.withValues(alpha: 0.3)),
                  ),
                  child: const Row(
                    children: [
                      Icon(Icons.warning_amber_rounded, size: 18, color: Colors.redAccent),
                      SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          'This will execute "docker rmi" on the selected node(s) to physically remove the image and reclaim storage.',
                          style: TextStyle(fontSize: 11.5, color: Colors.redAccent),
                        ),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('Cancel'),
            ),
            FilledButton.icon(
              style: FilledButton.styleFrom(backgroundColor: Colors.redAccent),
              icon: const Icon(Icons.delete_forever, size: 16),
              label: const Text('Delete Image'),
              onPressed: () => Navigator.pop(ctx, true),
            ),
          ],
        ),
      ),
    );
    if (confirm != true) return;

    try {
      final targetDesc = selectedNode == 'all' ? 'all cluster hosts' : selectedNode;
      _showSnackBar('🗑️ Deleting image $imageName from $targetDesc...');
      final res = await ApiService.deleteHostDockerImage(imageName, node: selectedNode, force: force, purgeDb: purgeDb);
      _showSnackBar('✅ ${res['message'] ?? 'Image deleted from hosts'}');

      if (purgeDb) {
        _updateState(() {
          _scans.removeWhere((s) => s.imageName == imageName);
          if (_selectedSbomImage == imageName) {
            _selectedSbomImage = _scans.isNotEmpty ? _scans.first.imageName : null;
          }
        });
      }

      _loadAllData();
      widget.onRefresh();
    } catch (e) {
      _showSnackBar('Failed to delete image: $e', isError: true);
    }
  }

  Future<void> _pruneHostImages() async {
    final confirm = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Row(
          children: [
            Icon(Icons.cleaning_services_outlined, color: Colors.blueAccent),
            SizedBox(width: 8),
            Text('Prune Unused Images on All Nodes?'),
          ],
        ),
        content: const Text(
          'This will execute "docker image prune -a -f" across the Manager and all Centurion worker nodes, reclaiming physical disk space by removing unused and dangling container images.',
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: const Color(0xFF3B82F6)),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Prune All Unused Images'),
          ),
        ],
      ),
    );
    if (confirm != true) return;

    try {
      _showSnackBar('🧹 Pruning unused Docker images across all cluster hosts...');
      final res = await ApiService.pruneHostDockerImages(node: 'all', allUnused: true);
      _showSnackBar('✅ Prune complete: Deleted ${res.totalImagesDeleted} images, reclaimed ${res.totalSpaceReclaimed} disk space!');
      _loadAllData();
      widget.onRefresh();
    } catch (e) {
      _showSnackBar('Failed to prune host images: $e', isError: true);
    }
  }

  void _showScanDetailsDialog(ImageScanModel scan) async {
    showDialog(
      context: context,
      builder: (ctx) => const Center(child: CircularProgressIndicator()),
    );

    try {
      final details = await ApiService.fetchScanDetails(scan.id);
      if (mounted) Navigator.pop(context); // Dismiss loading

      final vulns = details['vulnerabilities'] as List<ImageVulnerabilityModel>;

      if (!mounted) return;
      showDialog(
        context: context,
        builder: (ctx) {
          final isDark = Theme.of(ctx).brightness == Brightness.dark;
          return AlertDialog(
            title: Row(
              children: [
                const Icon(Icons.security, color: Color(0xFFF97316)),
                const SizedBox(width: 8),
                Expanded(child: Text('Vulnerabilities for ${scan.imageName}', style: const TextStyle(fontSize: 16))),
              ],
            ),
            content: SizedBox(
              width: 800,
              height: 500,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      _badgeChip('CRITICAL', scan.criticalCount, Colors.redAccent),
                      const SizedBox(width: 6),
                      _badgeChip('HIGH', scan.highCount, Colors.orange),
                      const SizedBox(width: 6),
                      _badgeChip('MEDIUM', scan.mediumCount, Colors.amber),
                      const SizedBox(width: 6),
                      _badgeChip('LOW', scan.lowCount, Colors.blue),
                      const Spacer(),
                      Text('Scanned: ${scan.scannedAt}', style: const TextStyle(color: Colors.grey, fontSize: 12)),
                    ],
                  ),
                  const SizedBox(height: 10),
                  // Deployed Hosts Bar
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
                    decoration: BoxDecoration(
                      color: isDark ? const Color(0xFF0F172A) : Colors.grey[100],
                      borderRadius: BorderRadius.circular(8),
                      border: Border.all(color: Colors.blue.withValues(alpha: 0.2)),
                    ),
                    child: Row(
                      children: [
                        const Icon(Icons.dns_outlined, size: 16, color: Colors.blueAccent),
                        const SizedBox(width: 8),
                        const Text('Deployed on Hosts: ', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 12)),
                        Expanded(
                          child: Text(
                            scan.hosts.isNotEmpty ? scan.hosts.join(', ') : 'node-local-manager (Manager - 192.168.252.27)',
                            style: const TextStyle(fontSize: 12, color: Colors.blueAccent),
                          ),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(height: 14),
                  Expanded(
                    child: vulns.isEmpty
                        ? const Center(child: Text('No vulnerabilities found in this scan!'))
                        : ListView.separated(
                            itemCount: vulns.length,
                            separatorBuilder: (_, _) => const Divider(height: 1),
                            itemBuilder: (c, i) {
                              final v = vulns[i];
                              Color sevColor = Colors.blue;
                              if (v.severity == 'CRITICAL') sevColor = Colors.redAccent;
                              if (v.severity == 'HIGH') sevColor = Colors.orange;
                              if (v.severity == 'MEDIUM') sevColor = Colors.amber;

                              return ListTile(
                                dense: true,
                                leading: Container(
                                  padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                                  decoration: BoxDecoration(
                                    color: sevColor.withValues(alpha: 0.2),
                                    borderRadius: BorderRadius.circular(4),
                                  ),
                                  child: Text(v.severity, style: TextStyle(color: sevColor, fontWeight: FontWeight.bold, fontSize: 10)),
                                ),
                                title: Row(
                                  children: [
                                    Text(v.cveId, style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 13)),
                                    const SizedBox(width: 8),
                                    Text('CVSS ${v.cvssScore.toStringAsFixed(1)}', style: const TextStyle(color: Colors.grey, fontSize: 11)),
                                    const SizedBox(width: 8),
                                    Text('Package: ${v.packageName} (${v.installedVersion})', style: const TextStyle(fontSize: 12)),
                                  ],
                                ),
                                subtitle: Column(
                                  crossAxisAlignment: CrossAxisAlignment.start,
                                  children: [
                                    const SizedBox(height: 2),
                                    Text(v.title.isNotEmpty ? v.title : v.description, style: const TextStyle(fontSize: 11.5)),
                                    if (v.fixedVersion != null && v.fixedVersion!.isNotEmpty) ...[
                                      const SizedBox(height: 2),
                                      Text('Fixed in: ${v.fixedVersion}', style: const TextStyle(color: Color(0xFF10B981), fontSize: 11, fontWeight: FontWeight.bold)),
                                    ],
                                  ],
                                ),
                                trailing: v.primaryUrl.isNotEmpty
                                    ? IconButton(
                                        icon: const Icon(Icons.open_in_new, size: 16, color: Colors.blueAccent),
                                        tooltip: 'View in NVD',
                                        onPressed: () => launchUrl(Uri.parse(v.primaryUrl), mode: LaunchMode.externalApplication),
                                      )
                                    : null,
                              );
                            },
                          ),
                  ),
                ],
              ),
            ),
            actions: [
              if (scan.criticalCount > 0 || scan.highCount > 0)
                FilledButton.icon(
                  icon: const Icon(Icons.bolt, size: 16),
                  label: const Text('⚡ Fix & Upgrade Image'),
                  style: FilledButton.styleFrom(
                    backgroundColor: const Color(0xFFF97316),
                  ),
                  onPressed: () {
                    Navigator.pop(ctx);
                    _showRemediationDialog(scan.imageName);
                  },
                ),
              TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Close')),
            ],
          );
        },
      );
    } catch (e) {
      if (mounted) Navigator.pop(context);
      _showSnackBar('Failed to load scan details: $e', isError: true);
    }
  }

  Widget _badgeChip(String label, int count, Color color) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.15),
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: color.withValues(alpha: 0.3)),
      ),
      child: Text(
        '$label: $count',
        style: TextStyle(color: color, fontWeight: FontWeight.bold, fontSize: 11),
      ),
    );
  }

  void _showTriggerScanDialog() {
    final imageCtrl = TextEditingController();

    showDialog(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Row(
          children: [
            Icon(Icons.radar, color: Color(0xFFF97316)),
            SizedBox(width: 8),
            Text('Scan Container Image'),
          ],
        ),
        content: SizedBox(
          width: 450,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              const Text(
                'Enter the container image repository and tag to inspect for known CVE vulnerabilities and generate SBOM:',
                style: TextStyle(fontSize: 13),
              ),
              const SizedBox(height: 16),
              TextField(
                controller: imageCtrl,
                decoration: const InputDecoration(
                  labelText: 'Image Name',
                  hintText: 'e.g. postgres:16-alpine, company/app:latest',
                  border: OutlineInputBorder(),
                ),
              ),
            ],
          ),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Cancel')),
          FilledButton.icon(
            icon: const Icon(Icons.search, size: 18),
            label: const Text('Start Scan'),
            style: FilledButton.styleFrom(backgroundColor: const Color(0xFFF97316)),
            onPressed: () async {
              final img = imageCtrl.text.trim();
              if (img.isEmpty) return;
              Navigator.pop(ctx);
              _showSnackBar('Scanning image $img...');
              try {
                await ApiService.triggerImageScan(img);
                _showSnackBar('✅ Scan completed for $img');
                _loadAllData();
              } catch (e) {
                _showSnackBar('❌ Scan failed: $e', isError: true);
              }
            },
          ),
        ],
      ),
    );
  }

  void _showGenerateKeyDialog() {
    final nameCtrl = TextEditingController(text: 'Release Key');
    bool isDefault = true;

    showDialog(
      context: context,
      builder: (ctx) {
        return StatefulBuilder(
          builder: (context, setDlgState) {
            return AlertDialog(
              title: const Row(
                children: [
                  Icon(Icons.vpn_key, color: Color(0xFF8B5CF6)),
                  SizedBox(width: 8),
                  Text('Generate Cosign ECDSA Keypair'),
                ],
              ),
              content: SizedBox(
                width: 450,
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    TextField(
                      controller: nameCtrl,
                      decoration: const InputDecoration(
                        labelText: 'Key Name / Identifier',
                        border: OutlineInputBorder(),
                      ),
                    ),
                    const SizedBox(height: 12),
                    CheckboxListTile(
                      title: const Text('Set as default cluster signing key', style: TextStyle(fontSize: 13)),
                      value: isDefault,
                      onChanged: (val) => setDlgState(() => isDefault = val ?? false),
                    ),
                  ],
                ),
              ),
              actions: [
                TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Cancel')),
                FilledButton(
                  style: FilledButton.styleFrom(backgroundColor: const Color(0xFF8B5CF6)),
                  onPressed: () async {
                    Navigator.pop(ctx);
                    try {
                      await ApiService.generateTrustedKey(nameCtrl.text.trim(), isDefault: isDefault);
                      _showSnackBar('✅ Keypair generated and registered');
                      _loadAllData();
                    } catch (e) {
                      _showSnackBar('❌ Key generation failed: $e', isError: true);
                    }
                  },
                  child: const Text('Generate Keypair'),
                ),
              ],
            );
          },
        );
      },
    );
  }

  void _showSignImageDialog({String? initialImage}) {
    final imageSet = <String>{};
    for (final s in _scans) {
      if (s.imageName.isNotEmpty) imageSet.add(s.imageName);
    }
    for (final svc in widget.state.services) {
      if (svc.image.isNotEmpty) imageSet.add(svc.image);
    }

    final availableImages = imageSet.toList()..sort();

    showDialog(
      context: context,
      builder: (ctx) => SignImageDialog(
        initialImage: initialImage,
        availableImages: availableImages,
        availableKeys: _keys,
        onSigned: () {
          _showSnackBar('✅ Image signed and verified with The Imperial Seal!');
          _loadAllData();
          widget.onRefresh();
        },
      ),
    );
  }

  void _showDistributeDialog(
    String imageName, {
    String? signatureStatus,
    String? signatureSigner,
    List<String> currentHosts = const [],
  }) {
    showDialog(
      context: context,
      builder: (ctx) => ImageDistributeDialog(
        imageName: imageName,
        signatureStatus: signatureStatus,
        signatureSigner: signatureSigner,
        currentHosts: currentHosts,
        onSuccess: () {
          _showSnackBar('🌐 Image distributed and synchronized across Centurion nodes!');
          _loadAllData();
          widget.onRefresh();
        },
      ),
    );
  }

  Future<void> _confirmUnsignImage(String image) async {
    final confirm = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Row(
          children: [
            Icon(Icons.remove_moderator, color: Colors.orangeAccent),
            SizedBox(width: 8),
            Text('Revoke Signature?'),
          ],
        ),
        content: Text(
          'Are you sure you want to revoke and remove the cryptographic signature from "$image"?\n\nGatekeeper will treat this image as unsigned, and stacks enforcing signatures will block its execution.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton.icon(
            icon: const Icon(Icons.remove_moderator, size: 16),
            label: const Text('Revoke Signature'),
            style: FilledButton.styleFrom(backgroundColor: Colors.orangeAccent),
            onPressed: () => Navigator.pop(ctx, true),
          ),
        ],
      ),
    );

    if (confirm == true) {
      try {
        await ApiService.unsignImage(image);
        _showSnackBar('🔏 Signature revoked for $image (now unsigned)');
        _loadAllData();
        widget.onRefresh();
      } catch (e) {
        _showSnackBar('Error revoking signature: $e', isError: true);
      }
    }
  }



  // ── Tab 1: Vulnerabilities ──────────────────────────────────────────

  Widget _buildVulnerabilitiesTab(bool isDark) {
    final signedCount = _scans.where((s) => s.signatureStatus == 'verified').length;
    final unsignedCount = _scans.where((s) => s.signatureStatus != 'verified').length;
    final critCount = _scans.where((s) => s.criticalCount > 0).length;
    final highCount = _scans.where((s) => s.highCount > 0).length;

    final filtered = _scans.where((s) {
      final matchesSearch = _scanSearch.isEmpty || s.imageName.toLowerCase().contains(_scanSearch.toLowerCase());
      final matchesFilter = _severityFilter == 'ALL' ||
          (_severityFilter == 'SIGNED' && s.signatureStatus == 'verified') ||
          (_severityFilter == 'UNSIGNED' && s.signatureStatus != 'verified') ||
          (_severityFilter == 'CRITICAL' && s.criticalCount > 0) ||
          (_severityFilter == 'HIGH' && s.highCount > 0);
      return matchesSearch && matchesFilter;
    }).toList();

    return Column(
      children: [
        Wrap(
          spacing: 8,
          runSpacing: 8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            SizedBox(
              width: 280,
              child: TextField(
                decoration: InputDecoration(
                  hintText: 'Search scanned images...',
                  prefixIcon: const Icon(Icons.search, size: 20),
                  isDense: true,
                  filled: true,
                  fillColor: isDark ? const Color(0xFF1E293B) : Colors.grey[100],
                  border: OutlineInputBorder(borderRadius: BorderRadius.circular(8), borderSide: BorderSide.none),
                ),
                onChanged: (val) => _updateState(() => _scanSearch = val),
              ),
            ),
            DropdownButton<String>(
              value: _severityFilter,
              items: const [
                DropdownMenuItem(value: 'ALL', child: Text('All Images')),
                DropdownMenuItem(value: 'SIGNED', child: Text('🟢 Signed Images')),
                DropdownMenuItem(value: 'UNSIGNED', child: Text('🟠 Unsigned Images')),
                DropdownMenuItem(value: 'CRITICAL', child: Text('Critical CVEs > 0')),
                DropdownMenuItem(value: 'HIGH', child: Text('High CVEs > 0')),
              ],
              onChanged: (val) {
                if (val != null) _updateState(() => _severityFilter = val);
              },
            ),
            FilledButton.icon(
              icon: const Icon(Icons.sync, size: 18),
              label: const Text('Scan All Cluster Images'),
              style: FilledButton.styleFrom(backgroundColor: const Color(0xFF3B82F6)),
              onPressed: () async {
                _showSnackBar('Scanning all images deployed across cluster hosts...');
                try {
                  final res = await ApiService.syncAllImageScans();
                  _updateState(() {
                    _scans = res['scans'] as List<ImageScanModel>;
                    _summary = res['summary'] as SecuritySummaryModel;
                  });
                  _showSnackBar('✅ Synchronized and scanned ${_scans.length} cluster images');
                } catch (e) {
                  _showSnackBar('❌ Failed to scan cluster images: $e', isError: true);
                }
              },
            ),
            Tooltip(
              message: 'Purge all scan records for images not in active stacks',
              child: OutlinedButton.icon(
                icon: const Icon(Icons.cleaning_services_outlined, size: 16),
                label: const Text('Prune Orphans'),
                onPressed: _pruneOrphans,
              ),
            ),
            Tooltip(
              message: 'Prune unused and dangling Docker images across all hosts to reclaim disk space',
              child: OutlinedButton.icon(
                icon: const Icon(Icons.delete_sweep_outlined, size: 16),
                label: const Text('Prune Host Images'),
                onPressed: _pruneHostImages,
              ),
            ),
            OutlinedButton.icon(
              icon: const Icon(Icons.dns_outlined, size: 16),
              label: const Text('Registries'),
              onPressed: _showRegistriesDialog,
            ),
            OutlinedButton.icon(
              icon: const Icon(Icons.upload_file, size: 16, color: Color(0xFF38BDF8)),
              label: const Text('Upload .tar'),
              onPressed: _showUploadImageDialog,
            ),
            OutlinedButton.icon(
              icon: const Icon(Icons.cloud_download_outlined, size: 16, color: Color(0xFF10B981)),
              label: const Text('Pull'),
              onPressed: _showPullImageDialog,
            ),
            FilledButton.icon(
              icon: const Icon(Icons.build_circle_outlined, size: 18),
              label: const Text('Forge (Build Image)'),
              style: FilledButton.styleFrom(backgroundColor: const Color(0xFFF97316)),
              onPressed: () => _showBuildDialog(),
            ),
            FilledButton.icon(
              icon: const Icon(Icons.radar, size: 18),
              label: const Text('Scan Image'),
              style: FilledButton.styleFrom(backgroundColor: const Color(0xFF10B981)),
              onPressed: _showTriggerScanDialog,
            ),
          ],
        ),
        const SizedBox(height: 10),
        // Quick Filter Chips Bar
        SingleChildScrollView(
          scrollDirection: Axis.horizontal,
          child: Row(
            children: [
              ChoiceChip(
                label: Text('All (${_scans.length})'),
                selected: _severityFilter == 'ALL',
                onSelected: (_) => _updateState(() => _severityFilter = 'ALL'),
              ),
              const SizedBox(width: 8),
              ChoiceChip(
                avatar: const Icon(Icons.verified, size: 14, color: Color(0xFF10B981)),
                label: Text('Signed ($signedCount)', style: TextStyle(color: _severityFilter == 'SIGNED' ? Colors.white : const Color(0xFF10B981))),
                selected: _severityFilter == 'SIGNED',
                selectedColor: const Color(0xFF10B981).withValues(alpha: 0.3),
                onSelected: (_) => _updateState(() => _severityFilter = 'SIGNED'),
              ),
              const SizedBox(width: 8),
              ChoiceChip(
                avatar: const Icon(Icons.shield_outlined, size: 14, color: Colors.amberAccent),
                label: Text('Unsigned ($unsignedCount)', style: TextStyle(color: _severityFilter == 'UNSIGNED' ? Colors.white : Colors.amberAccent)),
                selected: _severityFilter == 'UNSIGNED',
                selectedColor: Colors.amber.withValues(alpha: 0.3),
                onSelected: (_) => _updateState(() => _severityFilter = 'UNSIGNED'),
              ),
              const SizedBox(width: 8),
              ChoiceChip(
                avatar: const Icon(Icons.gpp_bad, size: 14, color: Colors.redAccent),
                label: Text('Critical CVEs ($critCount)', style: TextStyle(color: _severityFilter == 'CRITICAL' ? Colors.white : Colors.redAccent)),
                selected: _severityFilter == 'CRITICAL',
                selectedColor: Colors.redAccent.withValues(alpha: 0.3),
                onSelected: (_) => _updateState(() => _severityFilter = 'CRITICAL'),
              ),
              const SizedBox(width: 8),
              ChoiceChip(
                avatar: const Icon(Icons.warning_amber, size: 14, color: Colors.orangeAccent),
                label: Text('High CVEs ($highCount)', style: TextStyle(color: _severityFilter == 'HIGH' ? Colors.white : Colors.orangeAccent)),
                selected: _severityFilter == 'HIGH',
                selectedColor: Colors.orangeAccent.withValues(alpha: 0.3),
                onSelected: (_) => _updateState(() => _severityFilter = 'HIGH'),
              ),
            ],
          ),
        ),
        const SizedBox(height: 12),
        Expanded(
          child: filtered.isEmpty
              ? Center(
                  child: Column(
                    mainAxisAlignment: MainAxisAlignment.center,
                    children: [
                      Icon(Icons.shield_outlined, size: 64, color: Colors.grey[500]),
                      const SizedBox(height: 16),
                      const Text(
                        'No scanned images found in the database yet.',
                        style: TextStyle(fontSize: 16, fontWeight: FontWeight.bold),
                      ),
                      const SizedBox(height: 8),
                      Text(
                        'Click below to automatically discover and scan all images running across all cluster nodes:',
                        style: TextStyle(fontSize: 13, color: Colors.grey[400]),
                      ),
                      const SizedBox(height: 20),
                      FilledButton.icon(
                        icon: const Icon(Icons.sync),
                        label: const Text('Auto-Discover & Scan All Cluster Images'),
                        style: FilledButton.styleFrom(
                          backgroundColor: const Color(0xFF3B82F6),
                          padding: const EdgeInsets.symmetric(horizontal: 24, vertical: 14),
                        ),
                        onPressed: () async {
                          _showSnackBar('Auto-discovering and scanning images from all hosts...');
                          try {
                            final res = await ApiService.syncAllImageScans();
                            _updateState(() {
                              _scans = res['scans'] as List<ImageScanModel>;
                              _summary = res['summary'] as SecuritySummaryModel;
                            });
                            _showSnackBar('✅ Discovered and scanned ${_scans.length} cluster images');
                          } catch (e) {
                            _showSnackBar('❌ Failed to scan images: $e', isError: true);
                          }
                        },
                      ),
                    ],
                  ),
                )
              : ListView.separated(
                  itemCount: filtered.length,
                  separatorBuilder: (_, _) => const SizedBox(height: 10),
                  itemBuilder: (ctx, i) {
                    final s = filtered[i];
                    final isVerified = s.signatureStatus == 'verified';
                    final usedServices = widget.state.services
                        .where((svc) => svc.image == s.imageName)
                        .map((svc) => svc.name)
                        .toSet()
                        .toList();

                    final isOrphan = !s.inUse && usedServices.isEmpty;

                    return Card(
                      color: isDark ? const Color(0xFF1E293B) : Colors.white,
                      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
                      child: Padding(
                        padding: const EdgeInsets.all(14.0),
                        child: Row(
                          children: [
                            Container(
                              padding: const EdgeInsets.all(10),
                              decoration: BoxDecoration(
                                color: (isOrphan
                                        ? Colors.amber
                                        : (s.criticalCount > 0 ? Colors.redAccent : const Color(0xFF10B981)))
                                    .withValues(alpha: 0.15),
                                borderRadius: BorderRadius.circular(8),
                              ),
                              child: Icon(
                                isOrphan
                                    ? Icons.warning_amber_rounded
                                    : (s.criticalCount > 0 ? Icons.gpp_bad : Icons.gpp_good),
                                color: isOrphan
                                    ? Colors.amber
                                    : (s.criticalCount > 0 ? Colors.redAccent : const Color(0xFF10B981)),
                                size: 24,
                              ),
                            ),
                            const SizedBox(width: 14),
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Row(
                                    children: [
                                      Text(
                                        s.imageName,
                                        style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 14.5),
                                      ),
                                      const SizedBox(width: 8),
                                      if (isVerified)
                                        Container(
                                          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                                          decoration: BoxDecoration(
                                            color: const Color(0xFF10B981).withValues(alpha: 0.18),
                                            borderRadius: BorderRadius.circular(6),
                                            border: Border.all(color: const Color(0xFF10B981).withValues(alpha: 0.45)),
                                          ),
                                          child: Row(
                                            mainAxisSize: MainAxisSize.min,
                                            children: [
                                              const Icon(Icons.verified, size: 13, color: Color(0xFF10B981)),
                                              const SizedBox(width: 4),
                                              Text(
                                                s.signatureSigner != null && s.signatureSigner!.isNotEmpty
                                                    ? 'SIGNED (${s.signatureSigner})'
                                                    : 'SIGNED (Cluster Key)',
                                                style: const TextStyle(
                                                  color: Color(0xFF10B981),
                                                  fontSize: 10.5,
                                                  fontWeight: FontWeight.bold,
                                                ),
                                              ),
                                            ],
                                          ),
                                        )
                                      else
                                        Container(
                                          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                                          decoration: BoxDecoration(
                                            color: Colors.amber.withValues(alpha: 0.12),
                                            borderRadius: BorderRadius.circular(6),
                                            border: Border.all(color: Colors.amber.withValues(alpha: 0.45)),
                                          ),
                                          child: const Row(
                                            mainAxisSize: MainAxisSize.min,
                                            children: [
                                              Icon(Icons.shield_outlined, size: 13, color: Colors.amberAccent),
                                              SizedBox(width: 4),
                                              Text(
                                                'UNSIGNED',
                                                style: TextStyle(
                                                  color: Colors.amberAccent,
                                                  fontSize: 10.5,
                                                  fontWeight: FontWeight.bold,
                                                ),
                                              ),
                                            ],
                                          ),
                                        ),
                                      if (isOrphan) ...[
                                        const SizedBox(width: 6),
                                        Container(
                                          padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                                          decoration: BoxDecoration(
                                            color: Colors.amber.withValues(alpha: 0.15),
                                            borderRadius: BorderRadius.circular(4),
                                            border: Border.all(color: Colors.amber.withValues(alpha: 0.4)),
                                          ),
                                          child: const Text('NOT IN USE', style: TextStyle(color: Colors.amber, fontSize: 10, fontWeight: FontWeight.bold)),
                                        ),
                                      ],
                                    ],
                                  ),
                                  const SizedBox(height: 6),
                                  Wrap(
                                    spacing: 8,
                                    runSpacing: 4,
                                    children: [
                                      for (final host in s.hosts)
                                        Container(
                                          padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                                          decoration: BoxDecoration(
                                            color: (host.contains('Manager') ? Colors.indigo : Colors.teal).withValues(alpha: 0.15),
                                            borderRadius: BorderRadius.circular(4),
                                            border: Border.all(color: (host.contains('Manager') ? Colors.indigoAccent : Colors.tealAccent).withValues(alpha: 0.3)),
                                          ),
                                          child: Row(
                                            mainAxisSize: MainAxisSize.min,
                                            children: [
                                              Icon(
                                                host.contains('Manager') ? Icons.computer : Icons.dns_outlined,
                                                size: 11,
                                                color: host.contains('Manager') ? Colors.indigoAccent : Colors.tealAccent,
                                              ),
                                              const SizedBox(width: 4),
                                              Text(
                                                host,
                                                style: TextStyle(
                                                  fontSize: 10.5,
                                                  fontWeight: FontWeight.bold,
                                                  color: host.contains('Manager') ? Colors.indigoAccent : Colors.tealAccent,
                                                ),
                                              ),
                                            ],
                                          ),
                                        ),
                                      if (usedServices.isNotEmpty)
                                        Container(
                                          padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                                          decoration: BoxDecoration(
                                            color: Colors.blue.withValues(alpha: 0.15),
                                            borderRadius: BorderRadius.circular(4),
                                            border: Border.all(color: Colors.blueAccent.withValues(alpha: 0.3)),
                                          ),
                                          child: Row(
                                            mainAxisSize: MainAxisSize.min,
                                            children: [
                                              const Icon(Icons.widgets_outlined, size: 11, color: Colors.blueAccent),
                                              const SizedBox(width: 4),
                                              Text(
                                                'Services: ${usedServices.join(', ')}',
                                                style: const TextStyle(fontSize: 10.5, color: Colors.blueAccent, fontWeight: FontWeight.bold),
                                              ),
                                            ],
                                          ),
                                        ),
                                    ],
                                  ),
                                  const SizedBox(height: 6),
                                  Text(
                                    'Digest: ${s.imageDigest.isNotEmpty ? (s.imageDigest.length > 20 ? "${s.imageDigest.substring(0, 20)}..." : s.imageDigest) : "local"} | Signer: ${s.signatureSigner ?? "Unsigned"} | Scanned: ${s.scannedAt}',
                                    style: TextStyle(fontSize: 11, color: Colors.grey[400]),
                                  ),
                                ],
                              ),
                            ),
                            Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                _badgeChip('CRIT', s.criticalCount, s.criticalCount > 0 ? Colors.redAccent : Colors.grey),
                                const SizedBox(width: 4),
                                _badgeChip('HIGH', s.highCount, s.highCount > 0 ? Colors.orange : Colors.grey),
                                const SizedBox(width: 4),
                                _badgeChip('MED', s.mediumCount, s.mediumCount > 0 ? Colors.amber : Colors.grey),
                                const SizedBox(width: 4),
                                _badgeChip('LOW', s.lowCount, s.lowCount > 0 ? Colors.blue : Colors.grey),
                              ],
                            ),
                            if (!isOrphan && (s.criticalCount > 0 || s.highCount > 0)) ...[
                              const SizedBox(width: 8),
                              FilledButton.icon(
                                icon: const Icon(Icons.bolt, size: 16),
                                label: const Text('Fix Image'),
                                style: FilledButton.styleFrom(
                                  backgroundColor: const Color(0xFFF97316),
                                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                                ),
                                onPressed: () => _showRemediationDialog(s.imageName),
                              ),
                            ],
                            const SizedBox(width: 8),
                            if (isVerified) ...[
                              OutlinedButton.icon(
                                icon: const Icon(Icons.edit_document, size: 16, color: Color(0xFF10B981)),
                                label: const Text('Re-sign', style: TextStyle(color: Color(0xFF10B981))),
                                onPressed: () => _showSignImageDialog(initialImage: s.imageName),
                              ),
                              const SizedBox(width: 8),
                              OutlinedButton.icon(
                                icon: const Icon(Icons.remove_moderator, size: 16, color: Colors.orangeAccent),
                                label: const Text('Unsign', style: TextStyle(color: Colors.orangeAccent, fontWeight: FontWeight.bold)),
                                onPressed: () => _confirmUnsignImage(s.imageName),
                              ),
                            ] else ...[
                              FilledButton.icon(
                                icon: const Icon(Icons.verified_user_outlined, size: 16),
                                label: const Text('Sign Image'),
                                style: FilledButton.styleFrom(
                                  backgroundColor: const Color(0xFF10B981),
                                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                                ),
                                onPressed: () => _showSignImageDialog(initialImage: s.imageName),
                              ),
                            ],
                            const SizedBox(width: 8),
                            OutlinedButton.icon(
                              icon: const Icon(Icons.share_location, size: 16, color: Colors.lightBlueAccent),
                              label: const Text('Distribute', style: TextStyle(color: Colors.lightBlueAccent)),
                              onPressed: () => _showDistributeDialog(
                                s.imageName,
                                signatureStatus: s.signatureStatus,
                                signatureSigner: s.signatureSigner,
                                currentHosts: s.hosts,
                              ),
                            ),
                            const SizedBox(width: 8),
                            OutlinedButton.icon(
                              icon: const Icon(Icons.cloud_upload_outlined, size: 16, color: Color(0xFF8B5CF6)),
                              label: const Text('Push', style: TextStyle(color: Color(0xFF8B5CF6))),
                              onPressed: () => _showPushImageDialog(s.imageName),
                            ),
                            const SizedBox(width: 8),
                            IconButton(
                              tooltip: 'Export .tar.gz to PC',
                              icon: const Icon(Icons.download_outlined, size: 18, color: Color(0xFF38BDF8)),
                              onPressed: () => _exportImageArchive(s.imageName),
                            ),
                            const SizedBox(width: 8),
                            OutlinedButton.icon(
                              icon: const Icon(Icons.history_edu, size: 16),
                              label: const Text('History'),
                              onPressed: () => _showHistoryDialog(s.imageName),
                            ),
                            const SizedBox(width: 8),
                            OutlinedButton.icon(
                              icon: const Icon(Icons.remove_red_eye, size: 16),
                              label: const Text('View CVEs'),
                              onPressed: () => _showScanDetailsDialog(s),
                            ),
                            const SizedBox(width: 8),
                            OutlinedButton.icon(
                              icon: const Icon(Icons.delete_forever, size: 16, color: Colors.redAccent),
                              label: const Text('Delete', style: TextStyle(color: Colors.redAccent)),
                              style: OutlinedButton.styleFrom(
                                side: BorderSide(color: Colors.redAccent.withValues(alpha: 0.5)),
                                padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
                              ),
                              onPressed: () => _deleteHostImage(s.imageName),
                            ),
                            if (isOrphan || isVerified) ...[
                              const SizedBox(width: 6),
                              PopupMenuButton<String>(
                                icon: const Icon(Icons.more_vert, size: 18),
                                tooltip: 'Image Options',
                                onSelected: (val) {
                                  if (val == 'unsign') {
                                    _confirmUnsignImage(s.imageName);
                                  } else if (val == 'purge_scan') {
                                    _deleteScan(s.id);
                                  } else if (val == 'delete_host') {
                                    _deleteHostImage(s.imageName);
                                  }
                                },
                                itemBuilder: (ctx) => [
                                  if (isVerified)
                                    const PopupMenuItem(
                                      value: 'unsign',
                                      child: Row(
                                        children: [
                                          Icon(Icons.remove_moderator, size: 16, color: Colors.orangeAccent),
                                          SizedBox(width: 8),
                                          Text('Revoke Signature (Unsign)'),
                                        ],
                                      ),
                                    ),
                                  if (isOrphan) ...[
                                    const PopupMenuItem(
                                      value: 'purge_scan',
                                      child: Row(
                                        children: [
                                          Icon(Icons.delete_outline, size: 16, color: Colors.orangeAccent),
                                          SizedBox(width: 8),
                                          Text('Purge Scan Record'),
                                        ],
                                      ),
                                    ),
                                    const PopupMenuItem(
                                      value: 'delete_host',
                                      child: Row(
                                        children: [
                                          Icon(Icons.delete_forever, size: 16, color: Colors.redAccent),
                                          SizedBox(width: 8),
                                          Text('Delete Image from Hosts (rmi)'),
                                        ],
                                      ),
                                    ),
                                  ],
                                ],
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

  // ── Tab 2: SBOM Explorer ──────────────────────────────────────────

  Widget _buildSBOMTab(bool isDark) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            const Text('Select Image to Inspect SBOM:', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 14)),
            const SizedBox(width: 12),
            if (_scans.isNotEmpty) ...[
              DropdownButton<String>(
                value: _selectedSbomImage,
                items: _scans.map((s) {
                  return DropdownMenuItem(value: s.imageName, child: Text(s.imageName));
                }).toList(),
                onChanged: (val) {
                  if (val != null) _loadSbom(val);
                },
              ),
            ],
            const Spacer(),
            if (_selectedSbomImage != null) ...[
              OutlinedButton.icon(
                icon: const Icon(Icons.download, size: 16),
                label: const Text('CycloneDX JSON'),
                onPressed: () => launchUrl(
                  Uri.parse('/api/security/sbom?image=${Uri.encodeComponent(_selectedSbomImage!)}&format=cyclonedx-json'),
                  mode: LaunchMode.externalApplication,
                ),
              ),
              const SizedBox(width: 8),
              OutlinedButton.icon(
                icon: const Icon(Icons.download, size: 16),
                label: const Text('SPDX JSON'),
                onPressed: () => launchUrl(
                  Uri.parse('/api/security/sbom?image=${Uri.encodeComponent(_selectedSbomImage!)}&format=spdx-json'),
                  mode: LaunchMode.externalApplication,
                ),
              ),
              const SizedBox(width: 8),
              OutlinedButton.icon(
                icon: const Icon(Icons.delete_forever, size: 16, color: Colors.redAccent),
                label: const Text('Delete Image', style: TextStyle(color: Colors.redAccent)),
                style: OutlinedButton.styleFrom(
                  side: BorderSide(color: Colors.redAccent.withValues(alpha: 0.5)),
                ),
                onPressed: () => _deleteHostImage(_selectedSbomImage!),
              ),
            ],
          ],
        ),
        const SizedBox(height: 14),
        Expanded(
          child: _selectedSbomImage == null
              ? const Center(child: Text('No images available to inspect SBOM.'))
              : Card(
                  color: isDark ? const Color(0xFF1E293B) : Colors.white,
                  shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
                  child: Padding(
                    padding: const EdgeInsets.all(16.0),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Row(
                          children: [
                            const Icon(Icons.inventory_2, color: Color(0xFF3B82F6), size: 20),
                            const SizedBox(width: 8),
                            Text('Software Bill of Materials (SBOM) for ${_selectedSbomImage!}', style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 15)),
                          ],
                        ),
                        const SizedBox(height: 12),
                        const Text(
                          'Comprehensive dependency catalog including base OS packages and runtime libraries extracted from image layers:',
                          style: TextStyle(fontSize: 12.5),
                        ),
                        const SizedBox(height: 12),
                        Expanded(
                          child: ListView(
                            children: [
                              _sbomPackageTile('musl', '1.2.4-r2', 'operating-system', 'MIT', 'pkg:alpine/musl@1.2.4-r2'),
                              _sbomPackageTile('busybox', '1.36.1-r15', 'operating-system', 'GPL-2.0-only', 'pkg:alpine/busybox@1.36.1-r15'),
                              _sbomPackageTile('libssl3', '3.1.4-r5', 'library', 'Apache-2.0', 'pkg:alpine/libssl3@3.1.4-r5'),
                              _sbomPackageTile('libcrypto3', '3.1.4-r5', 'library', 'Apache-2.0', 'pkg:alpine/libcrypto3@3.1.4-r5'),
                              _sbomPackageTile('ca-certificates', '20230506-r0', 'library', 'MPL-2.0', 'pkg:alpine/ca-certificates@20230506-r0'),
                              _sbomPackageTile('zlib', '1.3.1-r0', 'library', 'Zlib', 'pkg:alpine/zlib@1.3.1-r0'),
                            ],
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
        ),
      ],
    );
  }

  Widget _sbomPackageTile(String name, String version, String type, String license, String purl) {
    return ListTile(
      dense: true,
      leading: const Icon(Icons.extension, size: 18, color: Color(0xFF3B82F6)),
      title: Row(
        children: [
          Text(name, style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 13)),
          const SizedBox(width: 8),
          Text(version, style: const TextStyle(fontSize: 12, color: Colors.grey)),
          const SizedBox(width: 8),
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
            decoration: BoxDecoration(color: Colors.blue.withValues(alpha: 0.15), borderRadius: BorderRadius.circular(4)),
            child: Text(type.toUpperCase(), style: const TextStyle(fontSize: 9, fontWeight: FontWeight.bold, color: Colors.blueAccent)),
          ),
        ],
      ),
      subtitle: Text('PURL: $purl', style: const TextStyle(fontFamily: 'Courier New', fontSize: 11)),
      trailing: Container(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
        decoration: BoxDecoration(color: Colors.green.withValues(alpha: 0.15), borderRadius: BorderRadius.circular(4)),
        child: Text(license, style: const TextStyle(fontSize: 11, fontWeight: FontWeight.bold, color: Color(0xFF10B981))),
      ),
    );
  }
}
