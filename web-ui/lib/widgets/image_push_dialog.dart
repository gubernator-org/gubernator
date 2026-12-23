import 'package:flutter/material.dart';
import '../models/models.dart';
import '../services/api_service.dart';

/// Tags and pushes a host Docker image to Docker Hub or a saved local/private registry.
class ImagePushDialog extends StatefulWidget {
  final String sourceImage;
  final List<Node> nodes;
  final VoidCallback onSuccess;

  const ImagePushDialog({
    super.key,
    required this.sourceImage,
    required this.nodes,
    required this.onSuccess,
  });

  @override
  State<ImagePushDialog> createState() => _ImagePushDialogState();
}

class _ImagePushDialogState extends State<ImagePushDialog> {
  final TextEditingController _targetCtrl = TextEditingController();
  String _registryId = '';
  String _nodeId = 'manager';
  List<RegistryCredentialModel> _registries = [];
  bool _pushing = false;
  String? _error;
  String _statusMsg = '';

  @override
  void initState() {
    super.initState();
    _targetCtrl.text = widget.sourceImage;
    _loadRegistries();
  }

  @override
  void dispose() {
    _targetCtrl.dispose();
    super.dispose();
  }

  Future<void> _loadRegistries() async {
    final list = await ApiService.fetchRegistries();
    if (mounted) {
      setState(() {
        _registries = list;
        if (list.isNotEmpty) {
          final def = list.firstWhere((r) => r.isDefault, orElse: () => list.first);
          _registryId = def.id;
          _recomputeTarget(def);
        }
      });
    }
  }

  void _recomputeTarget(RegistryCredentialModel? reg) {
    if (reg == null) {
      _targetCtrl.text = widget.sourceImage;
      return;
    }
    var base = widget.sourceImage;
    if (reg.registryUrl == 'docker.io') {
      if (!base.contains('/') && reg.username.isNotEmpty) {
        _targetCtrl.text = '${reg.username}/$base';
      } else {
        _targetCtrl.text = base;
      }
      return;
    }
    final parts = base.split('/');
    if (parts.length > 1 && (parts.first.contains('.') || parts.first.contains(':') || parts.first == 'localhost')) {
      base = parts.sublist(1).join('/');
    }
    _targetCtrl.text = '${reg.registryUrl}/$base';
  }

  Future<void> _push() async {
    setState(() {
      _pushing = true;
      _error = null;
      _statusMsg = 'Pushing ${_targetCtrl.text.trim()}...';
    });
    try {
      final res = await ApiService.pushRegistryImage(
        sourceImage: widget.sourceImage,
        targetImage: _targetCtrl.text.trim(),
        registryId: _registryId,
        nodeId: _nodeId,
      );
      if (!mounted) return;
      setState(() {
        _pushing = false;
        _statusMsg = 'Pushed ${res.image}${res.digest.isNotEmpty ? ' (${res.digest})' : ''} in ${res.duration}';
      });
      widget.onSuccess();
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _pushing = false;
        _error = e.toString();
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: const Row(
        children: [
          Icon(Icons.cloud_upload_outlined, color: Color(0xFF8B5CF6)),
          SizedBox(width: 8),
          Text('Push Image to Registry'),
        ],
      ),
      content: SizedBox(
        width: 500,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('Source Image: ${widget.sourceImage}', style: const TextStyle(fontSize: 12, fontWeight: FontWeight.bold)),
            const SizedBox(height: 12),
            DropdownButtonFormField<String>(
              initialValue: _registries.any((r) => r.id == _registryId) ? _registryId : '',
              decoration: const InputDecoration(labelText: 'Destination Registry', isDense: true),
              items: [
                const DropdownMenuItem(value: '', child: Text('Default / Docker Daemon auth')),
                ..._registries.map((r) => DropdownMenuItem(value: r.id, child: Text('${r.name} (${r.registryUrl})'))),
              ],
              onChanged: _pushing
                  ? null
                  : (v) {
                      setState(() {
                        _registryId = v ?? '';
                        final reg = _registries.where((r) => r.id == _registryId).firstOrNull;
                        _recomputeTarget(reg);
                      });
                    },
            ),
            const SizedBox(height: 10),
            TextField(
              controller: _targetCtrl,
              enabled: !_pushing,
              decoration: const InputDecoration(
                labelText: 'Target Image Tag',
                helperText: 'Automatically runs `docker tag` before pushing',
                isDense: true,
              ),
            ),
            const SizedBox(height: 10),
            DropdownButtonFormField<String>(
              initialValue: _nodeId,
              decoration: const InputDecoration(labelText: 'Source Host Node', isDense: true),
              items: [
                const DropdownMenuItem(value: 'manager', child: Text('Manager')),
                ...widget.nodes
                    .where((n) => n.role.toLowerCase() != 'manager')
                    .map((n) => DropdownMenuItem(value: n.id, child: Text('Worker: ${n.id} (${n.ip})'))),
              ],
              onChanged: _pushing ? null : (v) => setState(() => _nodeId = v ?? 'manager'),
            ),
            if (_pushing) ...[
              const SizedBox(height: 12),
              const LinearProgressIndicator(),
              const SizedBox(height: 4),
              Text(_statusMsg, style: const TextStyle(fontSize: 12)),
            ],
            if (!_pushing && _statusMsg.isNotEmpty) ...[
              const SizedBox(height: 10),
              Text('✓ $_statusMsg', style: const TextStyle(color: Color(0xFF10B981), fontSize: 12)),
            ],
            if (_error != null) ...[
              const SizedBox(height: 10),
              Text(_error!, style: const TextStyle(color: Colors.redAccent, fontSize: 12)),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(onPressed: _pushing ? null : () => Navigator.pop(context), child: const Text('Close')),
        FilledButton.icon(
          icon: const Icon(Icons.publish, size: 16),
          label: const Text('Push Image'),
          onPressed: _pushing ? null : _push,
        ),
      ],
    );
  }
}
