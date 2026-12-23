import 'package:flutter/material.dart';
import '../models/models.dart';
import '../services/api_service.dart';

/// Pulls an image from Docker Hub or a saved private/local registry onto Manager, a Worker, or all nodes.
class ImagePullDialog extends StatefulWidget {
  final List<Node> nodes;
  final String? initialImage;
  final String? initialRegistryId;
  final VoidCallback onSuccess;

  const ImagePullDialog({
    super.key,
    required this.nodes,
    this.initialImage,
    this.initialRegistryId,
    required this.onSuccess,
  });

  @override
  State<ImagePullDialog> createState() => _ImagePullDialogState();
}

class _ImagePullDialogState extends State<ImagePullDialog> {
  final TextEditingController _imageCtrl = TextEditingController();
  String _registryId = '';
  String _targetNode = 'manager';
  List<RegistryCredentialModel> _registries = [];
  List<RegistryCatalogEntryModel> _catalog = [];
  bool _loadingCatalog = false;
  bool _pulling = false;
  String? _error;
  String _statusMsg = '';
  List<String> _logs = [];

  @override
  void initState() {
    super.initState();
    _imageCtrl.text = widget.initialImage ?? '';
    _registryId = widget.initialRegistryId ?? '';
    _loadRegistries();
  }

  @override
  void dispose() {
    _imageCtrl.dispose();
    super.dispose();
  }

  Future<void> _loadRegistries() async {
    final list = await ApiService.fetchRegistries();
    if (mounted) setState(() => _registries = list);
  }

  Future<void> _browseCatalog() async {
    if (_registryId.isEmpty) return;
    setState(() {
      _loadingCatalog = true;
      _error = null;
      _catalog = [];
    });
    try {
      final entries = await ApiService.fetchRegistryCatalog(_registryId);
      if (mounted) setState(() => _catalog = entries);
    } catch (e) {
      if (mounted) setState(() => _error = e.toString());
    } finally {
      if (mounted) setState(() => _loadingCatalog = false);
    }
  }

  Future<void> _pull() async {
    final img = _imageCtrl.text.trim();
    if (img.isEmpty) return;
    setState(() {
      _pulling = true;
      _error = null;
      _statusMsg = 'Pulling $img...';
      _logs = [];
    });
    try {
      final res = await ApiService.pullRegistryImage(
        image: img,
        registryId: _registryId,
        nodeId: _targetNode,
      );
      if (!mounted) return;
      setState(() {
        _pulling = false;
        _statusMsg = 'Pulled ${res.image} in ${res.duration}';
        _logs = res.logs;
      });
      widget.onSuccess();
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _pulling = false;
        _error = e.toString();
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final selectedReg = _registries.where((r) => r.id == _registryId).firstOrNull;
    final canCatalog = selectedReg != null && selectedReg.registryUrl != 'docker.io';

    return AlertDialog(
      title: const Row(
        children: [
          Icon(Icons.cloud_download_outlined, color: Color(0xFF10B981)),
          SizedBox(width: 8),
          Text('Pull Image from Registry'),
        ],
      ),
      content: SizedBox(
        width: 560,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Expanded(
                    child: DropdownButtonFormField<String>(
                      initialValue: _registries.any((r) => r.id == _registryId) ? _registryId : '',
                      decoration: const InputDecoration(labelText: 'Source Registry', isDense: true),
                      items: [
                        const DropdownMenuItem(value: '', child: Text('Docker Hub (Public / Anonymous)')),
                        ..._registries.map((r) => DropdownMenuItem(value: r.id, child: Text('${r.name} (${r.registryUrl})'))),
                      ],
                      onChanged: _pulling
                          ? null
                          : (v) => setState(() {
                                _registryId = v ?? '';
                                _catalog = [];
                              }),
                    ),
                  ),
                  if (canCatalog) ...[
                    const SizedBox(width: 8),
                    OutlinedButton.icon(
                      icon: _loadingCatalog
                          ? const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2))
                          : const Icon(Icons.list_alt, size: 16),
                      label: const Text('Catalog'),
                      onPressed: _loadingCatalog ? null : _browseCatalog,
                    ),
                  ],
                ],
              ),
              if (_catalog.isNotEmpty) ...[
                const SizedBox(height: 10),
                Container(
                  constraints: const BoxConstraints(maxHeight: 160),
                  decoration: BoxDecoration(
                    border: Border.all(color: Theme.of(context).dividerColor),
                    borderRadius: BorderRadius.circular(8),
                  ),
                  child: ListView(
                    shrinkWrap: true,
                    children: _catalog.expand((repo) {
                      final tags = repo.tags.isEmpty ? ['latest'] : repo.tags;
                      return tags.map((tag) {
                        final ref = '${selectedReg!.registryUrl}/${repo.repository}:$tag';
                        return ListTile(
                          dense: true,
                          title: Text('${repo.repository}:$tag', style: const TextStyle(fontSize: 12)),
                          trailing: const Text('Select', style: TextStyle(fontSize: 11, color: Color(0xFF10B981))),
                          onTap: () => setState(() => _imageCtrl.text = ref),
                        );
                      });
                    }).toList(),
                  ),
                ),
              ],
              const SizedBox(height: 12),
              TextField(
                controller: _imageCtrl,
                enabled: !_pulling,
                decoration: const InputDecoration(
                  labelText: 'Image Reference',
                  hintText: 'nginx:alpine or registry.gbnt.local/myapp:v1',
                  isDense: true,
                ),
              ),
              const SizedBox(height: 12),
              DropdownButtonFormField<String>(
                initialValue: _targetNode,
                decoration: const InputDecoration(labelText: 'Target Node(s)', isDense: true),
                items: [
                  const DropdownMenuItem(value: 'manager', child: Text('Manager')),
                  const DropdownMenuItem(value: 'all', child: Text('All Cluster Nodes')),
                  ...widget.nodes
                      .where((n) => n.role.toLowerCase() != 'manager')
                      .map((n) => DropdownMenuItem(value: n.id, child: Text('Worker: ${n.id} (${n.ip})'))),
                ],
                onChanged: _pulling ? null : (v) => setState(() => _targetNode = v ?? 'manager'),
              ),
              if (_pulling) ...[
                const SizedBox(height: 12),
                const LinearProgressIndicator(),
                const SizedBox(height: 4),
                Text(_statusMsg, style: const TextStyle(fontSize: 12)),
              ],
              if (!_pulling && _statusMsg.isNotEmpty) ...[
                const SizedBox(height: 10),
                Text('✓ $_statusMsg', style: const TextStyle(color: Color(0xFF10B981), fontSize: 12)),
              ],
              if (_error != null) ...[
                const SizedBox(height: 10),
                Text(_error!, style: const TextStyle(color: Colors.redAccent, fontSize: 12)),
              ],
              if (_logs.isNotEmpty) ...[
                const SizedBox(height: 10),
                Container(
                  width: double.infinity,
                  constraints: const BoxConstraints(maxHeight: 150),
                  padding: const EdgeInsets.all(8),
                  decoration: BoxDecoration(
                    color: Colors.black.withValues(alpha: 0.35),
                    borderRadius: BorderRadius.circular(6),
                  ),
                  child: SingleChildScrollView(
                    child: SelectableText(
                      _logs.join('\n'),
                      style: const TextStyle(fontFamily: 'monospace', fontSize: 11),
                    ),
                  ),
                ),
              ],
            ],
          ),
        ),
      ),
      actions: [
        TextButton(onPressed: _pulling ? null : () => Navigator.pop(context), child: const Text('Close')),
        FilledButton.icon(
          icon: const Icon(Icons.download, size: 16),
          label: const Text('Pull Image'),
          onPressed: _pulling ? null : _pull,
        ),
      ],
    );
  }
}
