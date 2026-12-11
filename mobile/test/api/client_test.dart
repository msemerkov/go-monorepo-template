import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:acme/api/client.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

class _TrackingClient extends http.BaseClient {
  bool closed = false;

  @override
  Future<http.StreamedResponse> send(http.BaseRequest request) async {
    return http.StreamedResponse(const Stream.empty(), 204);
  }

  @override
  void close() {
    closed = true;
    super.close();
  }
}

void main() {
  group('ApiClient', () {
    test('formats ApiException toString', () {
      expect(
        const ApiException(404, 'not_found').toString(),
        'ApiException(404, not_found)',
      );
    });

    test('sends default Accept header and normalizes relative path', () async {
      late http.Request captured;
      final mock = MockClient((request) async {
        captured = request;
        return http.Response('{"ok":true}', 200);
      });
      final client = ApiClient(
        baseUrl: 'http://localhost:8080/',
        httpClient: mock,
      );

      final result = await client.getJson('api/test');

      expect(result, {'ok': true});
      expect(captured.url.toString(), 'http://localhost:8080/api/test');
      expect(captured.headers['Accept'], 'application/json');
    });

    test(
      'merges custom headers and preserves existing accept header',
      () async {
        final seenHeaders = <Map<String, String>>[];
        final mock = MockClient((request) async {
          seenHeaders.add(request.headers);
          return http.Response('{"ok":true}', 200);
        });
        final client = ApiClient(
          baseUrl: 'http://localhost:8080',
          httpClient: mock,
        );

        await client.getJson('/a', headers: const {'X-Custom': '1'});
        await client.getJson('/b', headers: const {'accept': 'text/plain'});

        expect(seenHeaders[0]['Accept'], 'application/json');
        expect(seenHeaders[0]['X-Custom'], '1');
        expect(seenHeaders[1]['accept'], 'text/plain');
        expect(seenHeaders[1].keys.toList(), ['accept']);
      },
    );

    test('returns null for 204 and 205 responses', () async {
      var code = 204;
      final mock = MockClient((request) async => http.Response('', code));
      final client = ApiClient(
        baseUrl: 'http://localhost:8080',
        httpClient: mock,
      );

      expect(await client.getJson('/empty'), isNull);
      code = 205;
      expect(await client.getJson('/reset'), isNull);
    });

    test(
      'throws invalid_response for malformed JSON or UTF-8 on 200',
      () async {
        var bytes = utf8.encode('{bad');
        final mock = MockClient(
          (request) async => http.Response.bytes(bytes, 200),
        );
        final client = ApiClient(
          baseUrl: 'http://localhost:8080',
          httpClient: mock,
        );

        await expectLater(
          client.getJson('/bad-json'),
          throwsA(
            isA<ApiException>()
                .having((e) => e.statusCode, 'statusCode', 200)
                .having((e) => e.code, 'code', 'invalid_response'),
          ),
        );

        bytes = Uint8List.fromList(const [0xff, 0xfe]);
        await expectLater(
          client.getJson('/bad-utf8'),
          throwsA(
            isA<ApiException>()
                .having((e) => e.statusCode, 'statusCode', 200)
                .having((e) => e.code, 'code', 'invalid_response'),
          ),
        );
      },
    );

    test(
      'extracts error codes from detail object, string, or falls back',
      () async {
        var body = '{"detail":{"error":"not_ready"}}';
        var status = 503;
        final mock = MockClient((request) async => http.Response(body, status));
        final client = ApiClient(
          baseUrl: 'http://localhost:8080',
          httpClient: mock,
        );

        await expectLater(
          client.getJson('/err'),
          throwsA(
            isA<ApiException>()
                .having((e) => e.statusCode, 'statusCode', 503)
                .having((e) => e.code, 'code', 'not_ready'),
          ),
        );

        body = '{"detail":"bad_request"}';
        status = 400;
        await expectLater(
          client.getJson('/err'),
          throwsA(
            isA<ApiException>().having((e) => e.code, 'code', 'bad_request'),
          ),
        );

        body = '{"detail":{"error":""}}';
        status = 422;
        await expectLater(
          client.getJson('/err'),
          throwsA(
            isA<ApiException>().having((e) => e.code, 'code', 'http_422'),
          ),
        );

        body = '[]';
        status = 500;
        await expectLater(
          client.getJson('/err'),
          throwsA(
            isA<ApiException>().having((e) => e.code, 'code', 'http_500'),
          ),
        );

        body = 'plain text';
        status = 502;
        await expectLater(
          client.getJson('/err'),
          throwsA(
            isA<ApiException>().having((e) => e.code, 'code', 'http_502'),
          ),
        );
      },
    );

    test('maps transport errors to network_error', () async {
      final errors = <Object>[
        TimeoutException('timed out'),
        http.ClientException('connection reset'),
        const SocketException('unreachable'),
        const FormatException('bad url'),
      ];

      for (final err in errors) {
        final mock = MockClient((request) async => throw err);
        final client = ApiClient(
          baseUrl: 'http://localhost:8080',
          httpClient: mock,
        );
        await expectLater(
          client.getJson('/err'),
          throwsA(
            isA<ApiException>()
                .having((e) => e.statusCode, 'statusCode', 0)
                .having((e) => e.code, 'code', 'network_error'),
          ),
        );
      }
    });

    test(
      'close does not close injected httpClient but default client closes',
      () {
        final injected = _TrackingClient();
        final clientWithInjected = ApiClient(
          baseUrl: 'http://localhost:8080',
          httpClient: injected,
        );
        clientWithInjected.close();
        expect(injected.closed, isFalse);

        final ownedClient = ApiClient(baseUrl: 'http://localhost:8080');
        ownedClient.close();
      },
    );
  });
}
