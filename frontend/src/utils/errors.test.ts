import { describe, expect, it } from 'vitest';

import { FALLBACK_MESSAGE, friendlyDetail } from './errors';

const KNOWN_CODES = [
  'not_found',
  'method_not_allowed',
  'not_ready',
  'internal_error',
  'network_error',
  'invalid_request',
  'bad_request',
  'not_authenticated',
  'forbidden',
  'conflict',
  'too_many_requests',
  'service_unavailable',
];

describe('friendlyDetail', () => {
  it('has the fallback text from the spec', () => {
    expect(FALLBACK_MESSAGE).toBe('Что-то пошло не так. Попробуйте ещё раз.');
  });

  it.each(KNOWN_CODES)('translates %s into its own Russian text', (code) => {
    const text = friendlyDetail(code);
    expect(text).not.toBe(FALLBACK_MESSAGE);
    expect(text).not.toBe(code);
    expect(text).toMatch(/[А-Яа-яЁё]/);
  });

  it('gives every known code a distinct text', () => {
    const texts = new Set(KNOWN_CODES.map(friendlyDetail));
    expect(texts.size).toBe(KNOWN_CODES.length);
  });

  it.each(['', 'http_500', 'http_0', 'session_expired', 'NOT_FOUND', 'constructor', 'toString'])(
    'falls back for unknown code %j',
    (code) => {
      expect(friendlyDetail(code)).toBe(FALLBACK_MESSAGE);
    },
  );
});
