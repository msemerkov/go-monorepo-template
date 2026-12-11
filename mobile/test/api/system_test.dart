import 'package:acme/api/client.dart';
import 'package:acme/api/system.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

void main() {
  group('fetchSystemStatus', () {
    test('parses valid response including missing optional fields', () async {
      final mock = MockClient((request) async {
        expect(request.url.path, '/api/system/status');
        return http.Response(
          '{"healthy":true,"services":['
          '{"name":"example","healthy":true,"version":"1.0.0","commit":"abc1234","started_at":"2026-01-02T03:04:05Z"},'
          '{"name":"worker","healthy":false}'
          ']}',
          200,
        );
      });
      final client = ApiClient(
        baseUrl: 'http://localhost:8080',
        httpClient: mock,
      );

      final status = await fetchSystemStatus(client);

      expect(status.healthy, isTrue);
      expect(status.services, hasLength(2));
      expect(status.services[0].name, 'example');
      expect(status.services[0].version, '1.0.0');
      expect(status.services[0].commit, 'abc1234');
      expect(status.services[0].startedAt, '2026-01-02T03:04:05Z');
      expect(status.services[1].name, 'worker');
      expect(status.services[1].healthy, isFalse);
      expect(status.services[1].version, isNull);
    });

    test('rejects invalid shapes with invalid_response', () {
      const invalidPayloads = <Object?>[
        null,
        'text',
        <String, Object?>{'healthy': 'yes', 'services': <Object?>[]},
        <String, Object?>{'healthy': true, 'services': 'bad'},
        <String, Object?>{
          'healthy': true,
          'services': <Object?>['not-a-map'],
        },
        <String, Object?>{
          'healthy': true,
          'services': <Object?>[
            <String, Object?>{'name': 123, 'healthy': true},
          ],
        },
        <String, Object?>{
          'healthy': true,
          'services': <Object?>[
            <String, Object?>{
              'name': 'example',
              'healthy': true,
              'version': 42,
            },
          ],
        },
      ];

      for (final payload in invalidPayloads) {
        expect(
          () => SystemStatus.fromJson(payload),
          throwsA(
            isA<ApiException>()
                .having((e) => e.statusCode, 'statusCode', 200)
                .having((e) => e.code, 'code', 'invalid_response'),
          ),
        );
      }
    });
  });
}
