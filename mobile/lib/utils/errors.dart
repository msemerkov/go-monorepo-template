const Map<String, String> _messages = {
  'not_found': 'Не найдено.',
  'method_not_allowed': 'Это действие не поддерживается.',
  'not_ready': 'Сервис ещё не готов. Попробуйте позже.',
  'internal_error': 'Внутренняя ошибка сервера. Попробуйте позже.',
  'network_error': 'Нет связи с сервером. Проверьте подключение к сети.',
  'invalid_request': 'Некорректные параметры запроса.',
  'bad_request': 'Некорректный запрос.',
  'not_authenticated': 'Требуется авторизация.',
  'forbidden': 'Доступ запрещён.',
  'conflict': 'Конфликт данных. Обновите страницу и повторите попытку.',
  'too_many_requests': 'Слишком много запросов. Попробуйте позже.',
  'service_unavailable': 'Сервис временно недоступен. Попробуйте позже.',
};

const String fallbackErrorMessage = 'Что-то пошло не так. Попробуйте ещё раз.';

String friendlyDetail(String code) {
  return _messages[code] ?? fallbackErrorMessage;
}
