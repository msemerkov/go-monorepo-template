import 'dart:async';

import 'package:flutter/material.dart';

import '../api/client.dart';
import '../api/system.dart';
import '../utils/errors.dart';

const Duration statusRefreshInterval = Duration(seconds: 15);
const String _emptyValue = '—';

String formatStartedAt(String? value) {
  if (value == null || value.isEmpty) {
    return _emptyValue;
  }
  final parsed = DateTime.tryParse(value);
  if (parsed == null) {
    return _emptyValue;
  }
  final local = parsed.toLocal();
  final y = local.year.toString().padLeft(4, '0');
  final m = local.month.toString().padLeft(2, '0');
  final d = local.day.toString().padLeft(2, '0');
  final hh = local.hour.toString().padLeft(2, '0');
  final mm = local.minute.toString().padLeft(2, '0');
  final ss = local.second.toString().padLeft(2, '0');
  return '$y-$m-$d $hh:$mm:$ss';
}

String _errorText(Object error) {
  return friendlyDetail(error is ApiException ? error.code : '');
}

class StatusScreen extends StatefulWidget {
  const StatusScreen({
    super.key,
    required this.client,
    this.refreshInterval = statusRefreshInterval,
  });

  final ApiClient client;
  final Duration refreshInterval;

  @override
  State<StatusScreen> createState() => _StatusScreenState();
}

class _StatusScreenState extends State<StatusScreen> {
  SystemStatus? _status;
  Object? _error;
  Timer? _timer;
  int _requestId = 0;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
    _timer = Timer.periodic(widget.refreshInterval, (_) => unawaited(_load()));
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  Future<void> _load() async {
    final id = ++_requestId;
    try {
      final result = await fetchSystemStatus(widget.client);
      if (!mounted || id != _requestId) {
        return;
      }
      setState(() {
        _status = result;
        _error = null;
      });
    } on Object catch (error) {
      if (!mounted || id != _requestId) {
        return;
      }
      setState(() {
        _error = error;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final status = _status;
    final error = _error;
    final colorScheme = Theme.of(context).colorScheme;

    return Scaffold(
      appBar: AppBar(
        title: const Text('Состояние системы'),
        actions: [
          IconButton(
            tooltip: 'Обновить',
            onPressed: () => unawaited(_load()),
            icon: const Icon(Icons.refresh),
          ),
        ],
      ),
      body: RefreshIndicator(
        onRefresh: _load,
        child: ListView(
          physics: const AlwaysScrollableScrollPhysics(),
          padding: const EdgeInsets.all(16),
          children: [
            if (error != null)
              Container(
                margin: const EdgeInsets.only(bottom: 12),
                padding: const EdgeInsets.all(12),
                decoration: BoxDecoration(
                  color: colorScheme.errorContainer,
                  borderRadius: BorderRadius.circular(8),
                ),
                child: Text(
                  _errorText(error),
                  style: TextStyle(color: colorScheme.onErrorContainer),
                ),
              ),
            if (status == null && error == null)
              const Text('Загрузка…')
            else if (status != null) ...[
              Text(
                status.healthy
                    ? 'Все сервисы работают'
                    : 'Есть недоступные сервисы',
                style: Theme.of(context).textTheme.titleMedium?.copyWith(
                  color: status.healthy
                      ? Colors.green.shade700
                      : colorScheme.error,
                ),
              ),
              const SizedBox(height: 12),
              for (final service in status.services)
                Card(
                  margin: const EdgeInsets.only(bottom: 8),
                  child: ListTile(
                    title: Text(service.name),
                    subtitle: Text(
                      'Версия: ${service.version == null || service.version!.isEmpty ? _emptyValue : service.version}\n'
                      'Запущен: ${formatStartedAt(service.startedAt)}',
                    ),
                    isThreeLine: true,
                    trailing: Text(
                      service.healthy ? 'работает' : 'недоступен',
                      style: TextStyle(
                        color: service.healthy
                            ? Colors.green.shade700
                            : colorScheme.error,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                ),
            ],
          ],
        ),
      ),
    );
  }
}
