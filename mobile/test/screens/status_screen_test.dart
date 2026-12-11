import 'dart:async';

import 'package:acme/api/client.dart';
import 'package:acme/screens/status_screen.dart';
import 'package:acme/utils/errors.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

void main() {
  group('formatStartedAt', () {
    test('returns em dash for null, empty, and invalid values', () {
      expect(formatStartedAt(null), '—');
      expect(formatStartedAt(''), '—');
      expect(formatStartedAt('not-a-date'), '—');
    });

    test('formats valid timestamp in local time', () {
      final expectedLocal = DateTime.parse('2026-05-01T12:34:56Z').toLocal();
      final formatted = formatStartedAt('2026-05-01T12:34:56Z');
      expect(
        formatted,
        '${expectedLocal.year.toString().padLeft(4, '0')}-'
        '${expectedLocal.month.toString().padLeft(2, '0')}-'
        '${expectedLocal.day.toString().padLeft(2, '0')} '
        '${expectedLocal.hour.toString().padLeft(2, '0')}:'
        '${expectedLocal.minute.toString().padLeft(2, '0')}:'
        '${expectedLocal.second.toString().padLeft(2, '0')}',
      );
    });
  });

  group('StatusScreen', () {
    testWidgets('shows loading then healthy services', (tester) async {
      final completer = Completer<http.Response>();
      final client = ApiClient(
        baseUrl: 'http://localhost:8080',
        httpClient: MockClient((_) => completer.future),
      );

      await tester.pumpWidget(
        MaterialApp(
          home: StatusScreen(
            client: client,
            refreshInterval: const Duration(hours: 1),
          ),
        ),
      );

      expect(find.text('Состояние системы'), findsOneWidget);
      expect(find.text('Загрузка…'), findsOneWidget);

      completer.complete(
        http.Response(
          '{"healthy":true,"services":['
          '{"name":"example","healthy":true,"version":"1.2.3","started_at":"2026-05-01T12:34:56Z"},'
          '{"name":"extra","healthy":true}'
          ']}',
          200,
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Все сервисы работают'), findsOneWidget);
      expect(find.text('example'), findsOneWidget);
      expect(find.text('extra'), findsOneWidget);
      expect(find.text('работает'), findsNWidgets(2));
      expect(find.textContaining('Версия: —'), findsOneWidget);
      expect(find.textContaining('Запущен: —'), findsOneWidget);
    });

    testWidgets('shows degraded status and recovers on refresh', (
      tester,
    ) async {
      var call = 0;
      final client = ApiClient(
        baseUrl: 'http://localhost:8080',
        httpClient: MockClient((_) async {
          call++;
          if (call == 1) {
            return http.Response('{"detail":{"error":"not_ready"}}', 503);
          }
          return http.Response(
            '{"healthy":false,"services":['
            '{"name":"example","healthy":false,"version":""}'
            ']}',
            200,
          );
        }),
      );

      await tester.pumpWidget(
        MaterialApp(
          home: StatusScreen(
            client: client,
            refreshInterval: const Duration(hours: 1),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(
        find.text('Сервис ещё не готов. Попробуйте позже.'),
        findsOneWidget,
      );

      await tester.tap(find.byTooltip('Обновить'));
      await tester.pumpAndSettle();

      expect(find.text('Есть недоступные сервисы'), findsOneWidget);
      expect(find.text('недоступен'), findsOneWidget);
      expect(find.textContaining('Версия: —'), findsOneWidget);
    });

    testWidgets(
      'shows fallback text for non-ApiException and refreshes via timer',
      (tester) async {
        var calls = 0;
        final client = ApiClient(
          baseUrl: 'http://localhost:8080',
          httpClient: MockClient((_) async {
            calls++;
            if (calls == 1) {
              throw StateError('boom');
            }
            return http.Response('{"healthy":true,"services":[]}', 200);
          }),
        );

        await tester.pumpWidget(
          MaterialApp(
            home: StatusScreen(
              client: client,
              refreshInterval: const Duration(milliseconds: 50),
            ),
          ),
        );
        await tester.pump();
        expect(find.text(fallbackErrorMessage), findsOneWidget);

        await tester.pump(const Duration(milliseconds: 60));
        await tester.pump();
        expect(find.text('Все сервисы работают'), findsOneWidget);
      },
    );

    testWidgets('ignores stale responses and unmounted completions', (
      tester,
    ) async {
      final first = Completer<http.Response>();
      final second = Completer<http.Response>();
      final third = Completer<http.Response>();
      var call = 0;
      final client = ApiClient(
        baseUrl: 'http://localhost:8080',
        httpClient: MockClient((_) {
          call++;
          if (call == 1) return first.future;
          if (call == 2) return second.future;
          return third.future;
        }),
      );

      await tester.pumpWidget(
        MaterialApp(
          home: StatusScreen(
            client: client,
            refreshInterval: const Duration(hours: 1),
          ),
        ),
      );

      // Trigger newer request before first finishes.
      await tester.tap(find.byTooltip('Обновить'));
      await tester.pump();

      second.complete(
        http.Response(
          '{"healthy":true,"services":[{"name":"fresh","healthy":true}]}',
          200,
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('fresh'), findsOneWidget);

      // Late completion of first request must be ignored.
      first.completeError(http.ClientException('stale error'));
      await tester.pumpAndSettle();
      expect(find.text('fresh'), findsOneWidget);

      // Trigger third request and unmount before it completes.
      await tester.tap(find.byTooltip('Обновить'));
      await tester.pump();
      await tester.pumpWidget(const SizedBox.shrink());
      third.complete(http.Response('{"healthy":false,"services":[]}', 200));
      await tester.pumpAndSettle();
    });
  });
}
