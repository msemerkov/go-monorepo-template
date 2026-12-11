import js from '@eslint/js';
import vitest from '@vitest/eslint-plugin';
import { defineConfig, globalIgnores } from 'eslint/config';
import reactHooks from 'eslint-plugin-react-hooks';
import reactRefresh from 'eslint-plugin-react-refresh';
import globals from 'globals';
import tseslint from 'typescript-eslint';

const apiPathMessage = 'Пути API берутся только из src/api/constants.ts.';
const disableDirectiveRe = /^eslint-disable(?:-(?:next-)?line)?(?=\s|$)/;
const validDisableRe =
  /^eslint-disable-next-line\s+([a-z0-9@_][a-z0-9@/_-]*(?:\s*,\s*[a-z0-9@_][a-z0-9@/_-]*)*)\s+--\s+\S/;
const disablePolicyRuleId = 'local/eslint-disable-policy';
const disablePolicyMessage =
  'Допускается только «// eslint-disable-next-line <правило> -- <причина>» с именем правила и причиной.';

const localPlugin = {
  processors: {
    'disable-policy': {
      supportsAutofix: true,
      preprocess(text) {
        return [text];
      },
      postprocess(messages) {
        return messages.flat().map((message) => {
          if (message.ruleId === disablePolicyRuleId && message.suppressions) {
            const unsuppressed = { ...message };
            delete unsuppressed.suppressions;
            return unsuppressed;
          }
          return message;
        });
      },
    },
  },
  rules: {
    'eslint-disable-policy': {
      meta: {
        type: 'problem',
        schema: [],
      },
      create(context) {
        return {
          Program() {
            for (const comment of context.sourceCode.getAllComments()) {
              const text = comment.value.trim();
              if (!disableDirectiveRe.test(text)) continue;
              const match = validDisableRe.exec(text);
              const disablesPolicy = match?.[1]
                .split(',')
                .some((rule) => rule.trim() === disablePolicyRuleId);
              if (comment.type !== 'Line' || !match || disablesPolicy) {
                context.report({ loc: comment.loc, message: disablePolicyMessage });
              }
            }
          },
        };
      },
    },
  },
};

export default defineConfig([
  globalIgnores(['dist', 'coverage', 'reports', '.stryker-tmp']),
  {
    files: ['**/*.{ts,tsx}'],
    processor: 'local/disable-policy',
    extends: [
      js.configs.recommended,
      tseslint.configs.recommended,
      reactHooks.configs.flat['recommended-latest'],
      reactRefresh.configs.vite,
    ],
    linterOptions: {
      reportUnusedDisableDirectives: 'error',
    },
    languageOptions: {
      ecmaVersion: 2023,
      globals: globals.browser,
    },
    plugins: { local: localPlugin },
    rules: {
      'local/eslint-disable-policy': 'error',
    },
  },
  {
    files: ['src/**/*.{ts,tsx}'],
    ignores: ['src/api/constants.ts', 'src/**/*.test.{ts,tsx}', 'src/test/**'],
    rules: {
      'no-restricted-syntax': [
        'error',
        { selector: 'Literal[value=/^\\/api(\\/|$)/]', message: apiPathMessage },
        { selector: 'TemplateElement[value.raw=/^\\/api(\\/|$)/]', message: apiPathMessage },
      ],
    },
  },
  {
    files: ['src/**/*.test.{ts,tsx}', 'src/test/**/*.{ts,tsx}'],
    plugins: { vitest },
    rules: {
      'vitest/no-focused-tests': 'error',
      'vitest/no-disabled-tests': 'error',
    },
  },
]);
