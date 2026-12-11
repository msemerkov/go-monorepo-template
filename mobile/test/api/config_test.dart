import 'package:acme/api/config.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  group('resolveApiBaseUrl', () {
    test('uses configured base url and strips trailing slashes', () {
      expect(
        resolveApiBaseUrl(configuredBaseUrl: '  https://api.example.com/// '),
        'https://api.example.com',
      );
    });

    test('uses emulator host on native android when empty', () {
      expect(
        resolveApiBaseUrl(
          configuredBaseUrl: '   ',
          platform: TargetPlatform.android,
          isWeb: false,
        ),
        'http://10.0.2.2:8080',
      );
    });

    test('uses localhost on ios and web when empty', () {
      expect(
        resolveApiBaseUrl(
          configuredBaseUrl: '',
          platform: TargetPlatform.iOS,
          isWeb: false,
        ),
        'http://127.0.0.1:8080',
      );
      expect(
        resolveApiBaseUrl(
          configuredBaseUrl: '',
          platform: TargetPlatform.android,
          isWeb: true,
        ),
        'http://127.0.0.1:8080',
      );
    });
  });
}
