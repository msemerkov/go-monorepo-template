import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:http/http.dart' as http;

import 'config.dart';

class ApiException implements Exception {
  const ApiException(this.statusCode, this.code);

  final int statusCode;
  final String code;

  @override
  String toString() => 'ApiException($statusCode, $code)';
}

class ApiClient {
  ApiClient({
    String? baseUrl,
    http.Client? httpClient,
    this.timeout = const Duration(seconds: 10),
  }) : baseUrl = resolveApiBaseUrl(configuredBaseUrl: baseUrl),
       _httpClient = httpClient ?? http.Client(),
       _ownsClient = httpClient == null;

  final String baseUrl;
  final Duration timeout;
  final http.Client _httpClient;
  final bool _ownsClient;

  Future<Object?> getJson(String path, {Map<String, String>? headers}) async {
    final normalizedPath = path.startsWith('/') ? path : '/$path';
    final mergedHeaders = _buildHeaders(headers);

    final http.Response response;
    try {
      final uri = Uri.parse('$baseUrl$normalizedPath');
      response = await _httpClient
          .get(uri, headers: mergedHeaders)
          .timeout(timeout);
    } on TimeoutException {
      throw const ApiException(0, 'network_error');
    } on http.ClientException {
      throw const ApiException(0, 'network_error');
    } on SocketException {
      throw const ApiException(0, 'network_error');
    } on FormatException {
      throw const ApiException(0, 'network_error');
    }

    final status = response.statusCode;
    if (status < 200 || status >= 300) {
      throw ApiException(status, _extractErrorCode(response));
    }
    if (status == 204 || status == 205) {
      return null;
    }

    try {
      return jsonDecode(utf8.decode(response.bodyBytes)) as Object?;
    } on FormatException {
      throw ApiException(status, 'invalid_response');
    }
  }

  void close() {
    if (_ownsClient) {
      _httpClient.close();
    }
  }

  static Map<String, String> _buildHeaders(Map<String, String>? headers) {
    if (headers == null) {
      return const {'Accept': 'application/json'};
    }
    final result = Map<String, String>.of(headers);
    final hasAccept = result.keys.any((key) => key.toLowerCase() == 'accept');
    if (!hasAccept) {
      result['Accept'] = 'application/json';
    }
    return result;
  }

  static String _extractErrorCode(http.Response response) {
    final fallback = 'http_${response.statusCode}';
    final Object? body;
    try {
      body = jsonDecode(utf8.decode(response.bodyBytes));
    } on FormatException {
      return fallback;
    }
    if (body is! Map<Object?, Object?>) {
      return fallback;
    }
    final detail = body['detail'];
    if (detail is String) {
      return detail.isNotEmpty ? detail : fallback;
    }
    if (detail is Map<Object?, Object?>) {
      final error = detail['error'];
      if (error is String && error.isNotEmpty) {
        return error;
      }
    }
    return fallback;
  }
}
