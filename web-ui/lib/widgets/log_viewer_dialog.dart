import 'dart:async';
import 'package:flutter/rendering.dart' show ScrollDirection;
import 'package:flutter/material.dart';
import 'package:web_socket_channel/web_socket_channel.dart';
import '../utils/log_buffer.dart';
import 'common_widgets.dart';

enum _LogStatus { connecting, streaming, ended, error, snapshot }

/// Live container log viewer fed by the task log WebSocket.
class LogViewerDialog extends StatefulWidget {
  final String taskId;
  final String containerName;
  final bool isUnikernel;

  /// Opens the WebSocket; replaceable in tests.
  final WebSocketChannel Function(Uri uri)? connect;

  /// Loads the REST snapshot used when the stream is unavailable.
  final Future<String> Function(String taskId) loadSnapshot;

  /// Copies text to the clipboard and reports whether anything was copied.
  final Future<bool> Function(String text) copyText;

  const LogViewerDialog({
    super.key,
    required this.taskId,
    required this.containerName,
    required this.loadSnapshot,
    required this.copyText,
    this.isUnikernel = false,
    this.connect,
  });

  @override
  State<LogViewerDialog> createState() => _LogViewerDialogState();
}

class _LogViewerDialogState extends State<LogViewerDialog> {
  final LogBuffer _buffer = LogBuffer(maxLines: 5000);
  final ScrollController _scroll = ScrollController();
  final TextEditingController _filterController = TextEditingController();
  WebSocketChannel? _channel;
  StreamSubscription<dynamic>? _sub;
  _LogStatus _status = _LogStatus.connecting;
  String? _statusDetail;
  bool _follow = true;
  String _filter = '';
  bool _gotFrame = false;
  bool _connectSlow = false;
  Timer? _slowTimer;
  bool _jumpScheduled = false;
  List<LogLine> _visible = const [];
  String? _visibleFilter;
  int _visibleGeneration = -1;

  @override
  void initState() {
    super.initState();
    _scroll.addListener(_onScroll);
    _connect();
  }

  void _connect() {
    _disconnect();
    _buffer.clear();
    _status = _LogStatus.connecting;
    _statusDetail = null;
    _gotFrame = false;
    _connectSlow = false;
    _slowTimer?.cancel();
    // A hung handshake must stay retryable.
    _slowTimer = Timer(const Duration(seconds: 8), () {
      if (mounted && _status == _LogStatus.connecting) setState(() => _connectSlow = true);
    });
    try {
      final uri = taskLogsStreamUri(Uri.base, widget.taskId);
      final channel = (widget.connect ?? WebSocketChannel.connect)(uri);
      _channel = channel;
      // Errors also reach the stream listener below.
      channel.ready.then((_) {
        if (mounted && identical(_channel, channel) && _status == _LogStatus.connecting) {
          setState(() => _status = _LogStatus.streaming);
        }
      }).catchError((Object _) {});
      _sub = channel.stream.listen(
        _onMessage,
        onError: (Object e) => _onStreamFailure(_LogStatus.error, 'Connection error: $e'),
        onDone: () {
          // An eof/error frame already set a final status.
          if (_status == _LogStatus.streaming || _status == _LogStatus.connecting) {
            _onStreamFailure(_LogStatus.ended, 'Connection closed');
          }
        },
      );
    } catch (e) {
      _status = _LogStatus.error;
      _statusDetail = 'Failed to connect: $e';
      _loadSnapshot();
    }
    if (mounted) setState(() {});
  }

  // The stream can be blocked by proxies (no Upgrade, rewritten Host) or by the
  // stream cap. If nothing arrived, fall back to the REST snapshot.
  void _onStreamFailure(_LogStatus status, String detail) {
    _finish(status, detail);
    if (!_gotFrame) _loadSnapshot();
  }

  Future<void> _loadSnapshot() async {
    final channel = _channel;
    try {
      final text = await widget.loadSnapshot(widget.taskId);
      if (!mounted || _gotFrame || !identical(channel, _channel)) return;
      setState(() {
        _buffer.clear();
        for (final l in text.split('\n')) {
          if (l.isNotEmpty) _buffer.add(LogLine('stdout', l));
        }
        _status = _LogStatus.snapshot;
        _statusDetail = 'Live stream unavailable, showing last 200 lines';
      });
      if (_follow) _jumpToEnd();
    } catch (_) {
      // Keep the stream error as the visible status.
    }
  }

  void _disconnect() {
    _slowTimer?.cancel();
    _sub?.cancel();
    _sub = null;
    _channel?.sink.close();
    _channel = null;
  }

  void _onMessage(dynamic raw) {
    if (raw is! String) return;
    final frame = LogFrame.parse(raw);
    if (frame == null) return;
    _gotFrame = true;
    if (frame.event == 'eof') {
      _finish(_LogStatus.ended, 'Container stopped logging');
    } else if (frame.event == 'timeout') {
      // The server caps a stream at 1h: informational, not a failure.
      _finish(_LogStatus.ended, 'Stream ended after 1h');
    } else if (frame.event != null) {
      _finish(_LogStatus.error, frame.message ?? frame.event);
    } else if (frame.line != null) {
      _status = _LogStatus.streaming;
      _buffer.add(frame.line!);
      // setState requests a frame and merges bursts into one build.
      if (mounted) setState(() {});
      if (_follow) _jumpToEnd();
    }
  }

  void _finish(_LogStatus status, String? detail) {
    if (!mounted) return;
    setState(() {
      _status = status;
      _statusDetail = detail;
    });
  }

  void _jumpToEnd() {
    // At most one jump per frame, however many lines arrived.
    if (!mounted || _jumpScheduled) return;
    _jumpScheduled = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _jumpScheduled = false;
      if (_follow && _scroll.hasClients) _scroll.jumpTo(_scroll.position.maxScrollExtent);
    });
  }

  // Scrolling up by hand turns follow off, like a pager's follow mode.
  void _onScroll() {
    if (!_scroll.hasClients || !_follow) return;
    final pos = _scroll.position;
    if (pos.userScrollDirection == ScrollDirection.forward && pos.pixels < pos.maxScrollExtent - 40) {
      setState(() => _follow = false);
    }
  }

  // Dragging the scrollbar reports no user scroll direction, so also check
  // where the view came to rest.
  bool _onScrollEnd(ScrollEndNotification n) {
    if (_follow && n.metrics.pixels < n.metrics.maxScrollExtent - 40) {
      setState(() => _follow = false);
    }
    return false;
  }

  void _togglePause() {
    setState(() {
      if (_buffer.paused) {
        _buffer.resume();
        if (_follow) _jumpToEnd();
      } else {
        _buffer.pause();
      }
    });
  }

  Future<void> _copy() async {
    final text = _currentView().map((l) => l.text).join('\n');
    final ok = await widget.copyText(text);
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(
      content: Text(ok ? 'Logs copied to clipboard' : 'Nothing to copy'),
      duration: const Duration(seconds: 2),
    ));
  }

  @override
  void dispose() {
    _disconnect();
    _scroll.dispose();
    _filterController.dispose();
    super.dispose();
  }

  // Recomputed only when the filter or the buffer contents changed.
  List<LogLine> _currentView() {
    if (_visibleFilter != _filter || _visibleGeneration != _buffer.generation) {
      _visible = _buffer.filtered(_filter);
      _visibleFilter = _filter;
      _visibleGeneration = _buffer.generation;
    }
    return _visible;
  }

  Color _lineColor(String stream) {
    switch (stream) {
      case 'stderr':
        return Colors.redAccent.shade100;
      case 'system':
        return Colors.amberAccent;
      default:
        return Colors.white;
    }
  }

  Widget _statusChip() {
    final String label;
    final Color color;
    switch (_status) {
      case _LogStatus.connecting:
        label = 'Connecting';
        color = Colors.orange;
      case _LogStatus.streaming:
        label = _buffer.paused ? 'Paused (${_buffer.pendingCount} new)' : 'Live';
        color = _buffer.paused ? Colors.orange : Colors.green;
      case _LogStatus.snapshot:
        label = _statusDetail ?? 'Snapshot';
        color = Colors.orange;
      case _LogStatus.ended:
        label = _statusDetail ?? 'Ended';
        color = Colors.grey;
      case _LogStatus.error:
        label = _statusDetail ?? 'Error';
        color = Colors.redAccent;
    }
    return Chip(
      avatar: Icon(Icons.circle, size: 10, color: color),
      label: Text(label, overflow: TextOverflow.ellipsis),
      visualDensity: VisualDensity.compact,
    );
  }

  @override
  Widget build(BuildContext context) {
    final visible = _currentView();
    final canReconnect = _status == _LogStatus.ended ||
        _status == _LogStatus.error ||
        _status == _LogStatus.snapshot ||
        (_status == _LogStatus.connecting && _connectSlow);
    return AlertDialog(
      title: Row(
        children: [
          RuntimeIcon(
            runtime: widget.isUnikernel ? 'unikernel' : 'docker',
            size: 18,
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              '${widget.isUnikernel ? 'Serial Logs' : 'Logs'}: ${widget.containerName}',
              overflow: TextOverflow.ellipsis,
            ),
          ),
          Flexible(child: _statusChip()),
        ],
      ),
      content: SizedBox(
        width: 900,
        height: 520,
        child: Column(
          children: [
            Wrap(
              spacing: 8,
              runSpacing: 4,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                SizedBox(
                  width: 240,
                  child: TextField(
                    controller: _filterController,
                    decoration: const InputDecoration(
                      isDense: true,
                      prefixIcon: Icon(Icons.search, size: 18),
                      hintText: 'Filter lines',
                      border: OutlineInputBorder(),
                    ),
                    onChanged: (v) => setState(() => _filter = v),
                  ),
                ),
                FilterChip(
                  avatar: const Icon(Icons.vertical_align_bottom, size: 16),
                  label: const Text('Follow'),
                  selected: _follow,
                  onSelected: (v) {
                    setState(() => _follow = v);
                    if (v) _jumpToEnd();
                  },
                ),
                OutlinedButton.icon(
                  icon: Icon(_buffer.paused ? Icons.play_arrow : Icons.pause, size: 18),
                  label: Text(_buffer.paused ? 'Resume' : 'Pause'),
                  onPressed: _togglePause,
                ),
                OutlinedButton.icon(
                  icon: const Icon(Icons.delete_sweep, size: 18),
                  label: const Text('Clear'),
                  onPressed: () => setState(_buffer.clear),
                ),
                OutlinedButton.icon(
                  icon: const Icon(Icons.copy, size: 18),
                  label: const Text('Copy'),
                  onPressed: _copy,
                ),
                if (canReconnect)
                  FilledButton.icon(
                    icon: const Icon(Icons.refresh, size: 18),
                    label: const Text('Reconnect'),
                    onPressed: _connect,
                  ),
              ],
            ),
            const SizedBox(height: 8),
            Expanded(
              child: Container(
                width: double.infinity,
                color: Colors.black,
                padding: const EdgeInsets.all(8),
                child: visible.isEmpty
                    ? Text(
                        _status == _LogStatus.connecting ? 'Connecting...' : 'No log lines yet.',
                        style: const TextStyle(fontFamily: 'Courier New', color: Colors.grey, fontSize: 12),
                      )
                    : SelectionArea(
                        child: NotificationListener<ScrollEndNotification>(
                          onNotification: _onScrollEnd,
                          child: ListView.builder(
                            controller: _scroll,
                            itemCount: visible.length,
                            itemBuilder: (_, i) => Text(
                              visible[i].text,
                              style: TextStyle(fontFamily: 'Courier New', color: _lineColor(visible[i].stream), fontSize: 12),
                            ),
                          ),
                        ),
                      ),
              ),
            ),
            Align(
              alignment: Alignment.centerRight,
              child: Text(
                '${visible.length}/${_buffer.length} lines (max ${_buffer.maxLines})',
                style: const TextStyle(fontSize: 11, color: Colors.grey),
              ),
            ),
          ],
        ),
      ),
      actions: [TextButton(onPressed: () => Navigator.pop(context), child: const Text('Close'))],
    );
  }
}
