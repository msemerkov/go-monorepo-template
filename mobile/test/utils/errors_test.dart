import 'package:acme/utils/errors.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  group('friendlyDetail', () {
    test('returns Russian message for known error codes', () {
      expect(friendlyDetail('not_found'), 'Не найдено.');
      expect(
        friendlyDetail('network_error'),
        'Нет связи с сервером. Проверьте подключение к сети.',
      );
      expect(
        friendlyDetail('internal_error'),
        'Внутренняя ошибка сервера. Попробуйте позже.',
      );
    });

    test('returns fallback message for unknown or empty code', () {
      expect(friendlyDetail('unknown_code'), fallbackErrorMessage);
      expect(friendlyDetail(''), fallbackErrorMessage);
    });
  });
}
