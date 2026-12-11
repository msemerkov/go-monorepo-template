import 'package:acme/api/client.dart';
import 'package:acme/app.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

void main() {
  testWidgets('AcmeApp renders StatusScreen and cleans up client', (
    tester,
  ) async {
    final client = ApiClient(
      baseUrl: 'http://localhost:8080',
      httpClient: MockClient(
        (_) async => http.Response('{"healthy":true,"services":[]}', 200),
      ),
    );

    await tester.pumpWidget(
      AcmeApp(apiClient: client, refreshInterval: const Duration(hours: 1)),
    );
    await tester.pumpAndSettle();

    expect(find.text('Состояние системы'), findsOneWidget);
    expect(find.text('Все сервисы работают'), findsOneWidget);

    await tester.pumpWidget(const AcmeApp(refreshInterval: Duration(hours: 1)));
    await tester.pump();
    await tester.pumpWidget(const SizedBox.shrink());
  });
}
