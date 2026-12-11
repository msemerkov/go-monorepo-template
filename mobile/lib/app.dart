import 'package:flutter/material.dart';

import 'api/client.dart';
import 'screens/status_screen.dart';

class AcmeApp extends StatefulWidget {
  const AcmeApp({
    super.key,
    this.apiClient,
    this.refreshInterval = statusRefreshInterval,
  });

  final ApiClient? apiClient;
  final Duration refreshInterval;

  @override
  State<AcmeApp> createState() => _AcmeAppState();
}

class _AcmeAppState extends State<AcmeApp> {
  ApiClient? _ownedClient;

  ApiClient get _client => widget.apiClient ?? (_ownedClient ??= ApiClient());

  @override
  void dispose() {
    _ownedClient?.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'Acme',
      theme: ThemeData(
        colorScheme: ColorScheme.fromSeed(seedColor: Colors.blue),
        useMaterial3: true,
      ),
      home: StatusScreen(
        client: _client,
        refreshInterval: widget.refreshInterval,
      ),
    );
  }
}
