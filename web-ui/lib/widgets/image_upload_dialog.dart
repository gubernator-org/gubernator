import 'dart:convert';
import 'dart:html' as html;
import 'package:flutter/material.dart';
import '../models/models.dart';
import '../services/api_service.dart';

/// Streams a local .tar / .tar.gz Docker image archive to the Manager using browser FormData
/// with real upload progress reporting, optional re-tagging, cluster distribution, and post-load registry push.
class ImageUploadDialog extends StatefulWidget {
  final List<Node> nodes;
  final VoidCallback onSuccess;

  const ImageUploadDialog({
    super.key,
    required this.nodes,
    required this.onSuccess,
  });

  @override
  State<ImageUploadDialog> createState() => _ImageUploadDialogState();
}

class _ImageUploadDialogState extends State<ImageUploadDialog> {
  html.File? _selectedFile;
  String _targetNode = 'manager';
  final TextEditingController _targetTagCtrl = TextEditingController();
  final TextEditingController _pushTagCtrl = TextEditingController();
  String _pushRegistryId = '';
  List<RegistryCredentialModel> _registries = [];

  bool _uploading = false;
  double _progress = 0.0;
  String _statusMsg = '';
  List<String> _logs = [];
  String? _error;

  @override
  void initState() {
    super.initState();
    _loadRegistries();
  }

  @override
  void dispose() {
    _targetTagCtrl.dispose();
    _pushTagCtrl.dispose();
    super.dispose();
  }

  Future<void> _loadRegistries() async {
    final list = await ApiService.fetchRegistries();
    if (mounted) setState(() => _registries = list);
  }

  void _pickFile() {
    final input = html.FileUploadInputElement()..accept = '.tar,.tar.gz,.tgz,application/x-tar,application/gzip';
    input.onChange.listen((_) {
      if (input.files != null && input.files!.isNotEmpty) {
        setState(() {
          _selectedFile = input.files!.first;
          _error = null;
          _statusMsg = '';
          _logs = [];
        });
      }
    });
    input.click();
  }

  void _startUpload() {
    final file = _selectedFile;
    if (file == null) return;

    setState(() {
      _uploading = true;
      _progress = 0.0;
      _error = null;
      _statusMsg = 'Uploading ${file.name}...';
      _logs = [];
    });

    final formData = html.FormData();
    formData.appendBlob('file', file, file.name);
    formData.append('node', _targetNode);
    if (_targetTagCtrl.text.trim().isNotEmpty) {
      formData.append('target_tag', _targetTagCtrl.text.trim());
    }
    if (_pushRegistryId.isNotEmpty) {
      formData.append('push_registry_id', _pushRegistryId);
      if (_pushTagCtrl.text.trim().isNotEmpty) {
        formData.append('push_target_tag', _pushTagCtrl.text.trim());
      }
    }

    final req = html.HttpRequest();
    req.open('POST', '/api/images/upload');
    final token = ApiService.authToken;
    if (token != null && token.isNotEmpty) {
      req.setRequestHeader('Authorization', 'Bearer $token');
    }

    req.upload.onProgress.listen((e) {
      if (!mounted) return;
      if (e.lengthComputable && (e.total ?? 0) > 0) {
        final pct = (e.loaded ?? 0) / e.total!;
        setState(() {
          _progress = pct.clamp(0.0, 1.0);
          _statusMsg = pct >= 1.0
              ? 'Loading image into Docker engine...'
              : 'Uploading... ${(pct * 100).toStringAsFixed(1)}%';
        });
      }
    });

    req.onLoad.listen((_) {
      if (!mounted) return;
      try {
        final data = jsonDecode(req.responseText ?? '{}') as Map<String, dynamic>;
        if (req.status == 200) {
          final res = ImageTransferResultModel.fromJson(data);
          setState(() {
            _uploading = false;
            _progress = 1.0;
            _statusMsg = 'Loaded ${res.image} in ${res.duration}';
            _logs = res.logs;
          });
          widget.onSuccess();
        } else {
          setState(() {
            _uploading = false;
            _error = data['error']?.toString() ?? 'Upload failed (${req.status})';
          });
        }
      } catch (e) {
        setState(() {
          _uploading = false;
          _error = 'Invalid server response (${req.status}): $e';
        });
      }
    });

    req.onError.listen((_) {
      if (!mounted) return;
      setState(() {
        _uploading = false;
        _error = 'Network error during upload.';
      });
    });

    req.send(formData);
  }

  String _formatSize(int bytes) {
    if (bytes >= 1024 * 1024 * 1024) return '${(bytes / (1024 * 1024 * 1024)).toStringAsFixed(2)} GB';
    if (bytes >= 1024 * 1024) return '${(bytes / (1024 * 1024)).toStringAsFixed(1)} MB';
    if (bytes >= 1024) return '${(bytes / 1024).toStringAsFixed(1)} KB';
    return '$bytes B';
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: const Row(
        children: [
          Icon(Icons.upload_file, color: Color(0xFF38BDF8)),
          SizedBox(width: 8),
          Text('Upload Docker Image (.tar / .tar.gz)'),
        ],
      ),
      content: SizedBox(
        width: 540,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Text(
                'Upload an archive exported with `docker save -o app.tar.gz app:tag`. '
                'Streams directly to disk (up to 4 GiB) and loads into Docker.',
                style: TextStyle(fontSize: 12, color: Colors.grey),
              ),
              const SizedBox(height: 12),
              InkWell(
                onTap: _uploading ? null : _pickFile,
                borderRadius: BorderRadius.circular(10),
                child: Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(18),
                  decoration: BoxDecoration(
                    borderRadius: BorderRadius.circular(10),
                    border: Border.all(color: const Color(0xFF38BDF8).withValues(alpha: 0.6)),
                    color: const Color(0xFF38BDF8).withValues(alpha: 0.06),
                  ),
                  child: Column(
                    children: [
                      const Icon(Icons.cloud_upload_outlined, size: 32, color: Color(0xFF38BDF8)),
                      const SizedBox(height: 6),
                      Text(
                        _selectedFile != null
                            ? '${_selectedFile!.name} (${_formatSize(_selectedFile!.size)})'
                            : 'Click to select .tar or .tar.gz image archive',
                        style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13),
                        textAlign: TextAlign.center,
                      ),
                    ],
                  ),
                ),
              ),
              const SizedBox(height: 12),
              DropdownButtonFormField<String>(
                initialValue: _targetNode,
                decoration: const InputDecoration(labelText: 'Target Cluster Node(s)', isDense: true),
                items: [
                  const DropdownMenuItem(value: 'manager', child: Text('Manager only')),
                  const DropdownMenuItem(value: 'all', child: Text('All Cluster Nodes (Load & Distribute)')),
                  ...widget.nodes
                      .where((n) => n.role.toLowerCase() != 'manager')
                      .map((n) => DropdownMenuItem(value: n.id, child: Text('Worker: ${n.id} (${n.ip})'))),
                ],
                onChanged: _uploading ? null : (v) => setState(() => _targetNode = v ?? 'manager'),
              ),
              const SizedBox(height: 10),
              TextField(
                controller: _targetTagCtrl,
                enabled: !_uploading,
                decoration: const InputDecoration(
                  labelText: 'Optional Re-tag after load',
                  hintText: 'e.g. my-app:prod',
                  isDense: true,
                ),
              ),
              const SizedBox(height: 10),
              DropdownButtonFormField<String>(
                initialValue: _registries.any((r) => r.id == _pushRegistryId) ? _pushRegistryId : '',
                decoration: const InputDecoration(labelText: 'Optional: Auto-Push to Registry after load', isDense: true),
                items: [
                  const DropdownMenuItem(value: '', child: Text('Do not push')),
                  ..._registries.map((r) => DropdownMenuItem(value: r.id, child: Text('${r.name} (${r.registryUrl})'))),
                ],
                onChanged: _uploading ? null : (v) => setState(() => _pushRegistryId = v ?? ''),
              ),
              if (_pushRegistryId.isNotEmpty) ...[
                const SizedBox(height: 10),
                TextField(
                  controller: _pushTagCtrl,
                  enabled: !_uploading,
                  decoration: const InputDecoration(
                    labelText: 'Target Registry Tag (optional)',
                    hintText: 'org/my-app:v1',
                    isDense: true,
                  ),
                ),
              ],
              if (_uploading || _progress > 0) ...[
                const SizedBox(height: 14),
                LinearProgressIndicator(value: _uploading && _progress >= 1.0 ? null : _progress),
                const SizedBox(height: 4),
                Text(_statusMsg, style: const TextStyle(fontSize: 12)),
              ],
              if (_error != null) ...[
                const SizedBox(height: 10),
                Text(_error!, style: const TextStyle(color: Colors.redAccent, fontSize: 12)),
              ],
              if (_logs.isNotEmpty) ...[
                const SizedBox(height: 10),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(8),
                  decoration: BoxDecoration(
                    color: Colors.black.withValues(alpha: 0.35),
                    borderRadius: BorderRadius.circular(6),
                  ),
                  child: SelectableText(
                    _logs.join('\n'),
                    style: const TextStyle(fontFamily: 'monospace', fontSize: 11),
                  ),
                ),
              ],
            ],
          ),
        ),
      ),
      actions: [
        TextButton(onPressed: _uploading ? null : () => Navigator.pop(context), child: const Text('Close')),
        FilledButton.icon(
          icon: const Icon(Icons.upload, size: 16),
          label: const Text('Upload & Load'),
          onPressed: (_uploading || _selectedFile == null) ? null : _startUpload,
        ),
      ],
    );
  }
}
