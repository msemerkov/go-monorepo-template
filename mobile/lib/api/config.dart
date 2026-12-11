import 'package:flutter/foundation.dart';

const String defaultApiBaseUrlEnv = String.fromEnvironment('API_BASE_URL');

String resolveApiBaseUrl({
  String? configuredBaseUrl,
  TargetPlatform? platform,
  bool? isWeb,
}) {
  final raw = (configuredBaseUrl ?? defaultApiBaseUrlEnv).trim();
  final trimmed = raw.replaceFirst(RegExp(r'/+$'), '');
  if (trimmed.isNotEmpty) {
    return trimmed;
  }
  final runningOnWeb = isWeb ?? kIsWeb;
  final targetPlatform = platform ?? defaultTargetPlatform;
  if (!runningOnWeb && targetPlatform == TargetPlatform.android) {
    return 'http://10.0.2.2:8080';
  }
  return 'http://127.0.0.1:8080';
}
