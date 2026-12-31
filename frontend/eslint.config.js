import path from 'node:path';
import js from '@eslint/js';
import vitest from '@vitest/eslint-plugin';
import { SourceCode } from 'eslint';
import { defineConfig, globalIgnores } from 'eslint/config';
import reactHooks from 'eslint-plugin-react-hooks';
import reactRefresh from 'eslint-plugin-react-refresh';
import globals from 'globals';
import tseslint from 'typescript-eslint';

const apiPathMessage = 'ARCH-009: Пути API берутся только из src/api/constants.ts.';
const disableDirectiveRe = /^eslint-disable(?:-(?:next-)?line)?(?=\s|$)/;
const validDisableRe =
  /^eslint-disable-next-line\s+([a-z0-9@_][a-z0-9@/_-]*(?:\s*,\s*[a-z0-9@_][a-z0-9@/_-]*)*)\s+--\s+\S/;
const disablePolicyRuleId = 'local/eslint-disable-policy';
const disablePolicyMessage =
  'Допускается только «// eslint-disable-next-line <правило> -- <причина>» с именем правила и причиной.';

const protectedRules = new Set([
  disablePolicyRuleId,
  'local/api-transport',
  'no-restricted-syntax',
]);

// Inline rule configuration takes effect before rules run, so postprocessing
// alone cannot recover diagnostics from a rule switched off in the source.
const policyParser = {
  ...tseslint.parser,
  parseForESLint(text, options) {
    const result = tseslint.parser.parseForESLint(text, options);
    const { configs } = new SourceCode(text, result.ast).applyInlineConfig();
    const overrides = new Set(
      configs
        .filter(({ config }) => Object.keys(config.rules).some((id) => protectedRules.has(id)))
        .map(({ loc }) => loc),
    );
    result.ast.comments = result.ast.comments.filter((comment) => !overrides.has(comment.loc));
    result.services.policyOverrides = overrides;
    return result;
  },
};

const browserGlobals = new Set(['window', 'globalThis', 'self']);
const transportNames = new Set(['fetch', 'XMLHttpRequest']);

function propertyName(node, computed) {
  if (!computed) return node.name;
  if (node.type === 'TemplateLiteral' && !node.expressions.length)
    return node.quasis[0].value.cooked;
  return node.value;
}

function readsTransport(id) {
  if (transportNames.has(id.name)) return true;
  if (!browserGlobals.has(id.name)) return false;
  let node = id;
  let parent = node.parent;
  while (parent) {
    if (parent.type === 'MemberExpression' && parent.object === node) {
      const name = propertyName(parent.property, parent.computed);
      if (transportNames.has(name)) return true;
      if (!browserGlobals.has(name)) return false;
    } else if (
      parent.expression !== node ||
      ![
        'TSAsExpression',
        'TSTypeAssertion',
        'TSNonNullExpression',
        'TSSatisfiesExpression',
        'ChainExpression',
      ].includes(parent.type)
    ) {
      break;
    }
    node = parent;
    parent = node.parent;
  }
  const pattern = parent.init === node ? parent.id : parent.right === node ? parent.left : null;
  return (
    pattern?.type === 'ObjectPattern' &&
    pattern.properties.some(
      (prop) =>
        prop.type === 'Property' && transportNames.has(propertyName(prop.key, prop.computed)),
    )
  );
}

const localPlugin = {
  processors: {
    'disable-policy': {
      supportsAutofix: true,
      preprocess(text) {
        return [text];
      },
      postprocess(messages, filename) {
        const file = path
          .relative(path.dirname(import.meta.dirname), filename)
          .split(path.sep)
          .join('/');
        return messages.flat().map((message) => {
          const arch = /^ARCH-00[79]:/.test(message.message);
          if (!arch && message.ruleId !== disablePolicyRuleId) return message;
          const diagnostic = { ...message };
          delete diagnostic.suppressions;
          if (arch) diagnostic.message = message.message.replace(': ', () => ': ' + file + ': ');
          return diagnostic;
        });
      },
    },
  },
  rules: {
    'api-transport': {
      meta: { type: 'problem', schema: [] },
      create(context) {
        return {
          'Program:exit'() {
            for (const scope of context.sourceCode.scopeManager.scopes) {
              for (const ref of scope.references) {
                if (ref.resolved?.defs.length || !ref.isValueReference || !ref.isRead()) continue;
                if (readsTransport(ref.identifier)) {
                  context.report({
                    node: ref.identifier,
                    message: 'ARCH-007: Используйте apiFetch из src/api/client.ts.',
                  });
                }
              }
            }
          },
        };
      },
    },
    'eslint-disable-policy': {
      meta: {
        type: 'problem',
        schema: [],
      },
      create(context) {
        return {
          Program() {
            for (const loc of context.sourceCode.parserServices.policyOverrides) {
              context.report({
                loc,
                message: 'Менять защищённые правила можно только в frontend/eslint.config.js.',
              });
            }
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
    files: ['**/*.{ts,tsx}', 'src/**/*.{js,jsx}'],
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
      parser: policyParser,
      ecmaVersion: 2023,
      globals: globals.browser,
    },
    plugins: { local: localPlugin },
    rules: {
      'local/eslint-disable-policy': 'error',
    },
  },
  {
    files: ['src/**/*.{js,jsx,ts,tsx}'],
    ignores: ['src/api/client.ts', 'src/**/*.test.{js,jsx,ts,tsx}', 'src/test/**'],
    rules: { 'local/api-transport': 'error' },
  },
  {
    files: ['src/**/*.{js,jsx,ts,tsx}'],
    ignores: ['src/api/constants.ts', 'src/**/*.test.{js,jsx,ts,tsx}', 'src/test/**'],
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
