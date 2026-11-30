const MESSAGES = new Map<string, string>([
  ['not_found', 'Не найдено.'],
  ['method_not_allowed', 'Это действие не поддерживается.'],
  ['not_ready', 'Сервис ещё не готов. Попробуйте позже.'],
  ['internal_error', 'Внутренняя ошибка сервера. Попробуйте позже.'],
  ['network_error', 'Нет связи с сервером. Проверьте подключение к сети.'],
]);

export const FALLBACK_MESSAGE = 'Что-то пошло не так. Попробуйте ещё раз.';

export function friendlyDetail(code: string): string {
  return MESSAGES.get(code) ?? FALLBACK_MESSAGE;
}
