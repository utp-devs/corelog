// @ts-check
import { readdirSync, statSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { join, dirname } from 'node:path';
import eslint from '@eslint/js';
import tseslint from 'typescript-eslint';
import angular from 'angular-eslint';

const root = dirname(fileURLToPath(import.meta.url));

/** Names of the feature entry points (projects/features/<name>). */
const featureNames = readdirSync(join(root, 'projects/features')).filter(
  (name) => statSync(join(root, 'projects/features', name)).isDirectory() && name !== 'src',
);

const msgFeatures = (from) =>
  `${from} must not depend on features. Move the shared contract to core.`;

/** Import restrictions that enforce the layering: core <- ui <- features <- apps. */
export const boundaryConfigs = [
  {
    name: 'boundaries/core',
    files: ['projects/core/**/*.ts'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            { group: ['@corelog/ui', '@corelog/ui/*'], message: 'core must not import ui.' },
            { group: ['@corelog/features', '@corelog/features/*'], message: msgFeatures('core') },
            {
              group: ['**/projects/ui/**', '**/projects/features/**'],
              message: 'core must not import ui or features.',
            },
          ],
        },
      ],
    },
  },
  {
    name: 'boundaries/ui',
    files: ['projects/ui/**/*.ts'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            { group: ['@corelog/features', '@corelog/features/*'], message: msgFeatures('ui') },
            { group: ['**/projects/features/**'], message: msgFeatures('ui') },
          ],
        },
      ],
    },
  },
  ...featureNames.map((name) => ({
    name: `boundaries/features/${name}`,
    files: [`projects/features/${name}/**/*.ts`],
    rules: {
      // Warning until the remaining cross-feature imports are moved behind core contracts.
      'no-restricted-imports': [
        'warn',
        {
          patterns: [
            {
              regex: '^@corelog/features(/(?!' + name + '($|/)).*)?$',
              message: 'A feature must not import another feature. Share through core contracts.',
            },
          ],
        },
      ],
    },
  })),
  {
    name: 'boundaries/apps',
    files: ['projects/{portal,workspace,admin}/**/*.ts'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: ['**/projects/{portal,workspace,admin}/**'],
              message: 'Apps must not import other apps.',
            },
          ],
        },
      ],
    },
  },
];

export default tseslint.config(
  {
    ignores: [
      'dist/**',
      '.angular/**',
      'out-tsc/**',
      'coverage/**',
      'node_modules/**',
      'test-results/**',
      'playwright-report/**',
      'playwright/.auth/**',
      'scripts/**',
    ],
  },
  {
    files: ['**/*.ts'],
    extends: [
      eslint.configs.recommended,
      ...tseslint.configs.recommended,
      ...angular.configs.tsRecommended,
    ],
    processor: angular.processInlineTemplates,
    rules: {
      '@angular-eslint/directive-selector': [
        'error',
        { type: 'attribute', prefix: 'app', style: 'camelCase' },
      ],
      '@angular-eslint/component-selector': [
        'error',
        { type: 'element', prefix: 'app', style: 'kebab-case' },
      ],
      '@angular-eslint/component-max-inline-declarations': [
        'error',
        { template: 0, styles: 0, animations: 0 },
      ],
      '@angular-eslint/prefer-standalone': 'error',
      '@angular-eslint/prefer-on-push-component-change-detection': 'error',
      '@angular-eslint/prefer-inject': 'warn',
      // Public API names such as (change) or (select) are deliberate in the design system.
      '@angular-eslint/no-input-rename': 'warn',
      '@angular-eslint/no-output-native': 'warn',
      // The CSV export prepends a byte order mark inside a template literal on purpose.
      'no-irregular-whitespace': ['error', { skipTemplates: true, skipStrings: true }],
      '@typescript-eslint/no-explicit-any': 'warn',
      '@typescript-eslint/no-unused-vars': [
        'warn',
        { argsIgnorePattern: '^_', varsIgnorePattern: '^_' },
      ],
    },
  },
  {
    files: ['**/*.html'],
    extends: [...angular.configs.templateRecommended, ...angular.configs.templateAccessibility],
    rules: {
      '@angular-eslint/template/click-events-have-key-events': 'warn',
      '@angular-eslint/template/interactive-supports-focus': 'warn',
      '@angular-eslint/template/label-has-associated-control': 'warn',
      '@angular-eslint/template/no-autofocus': 'warn',
    },
  },
  {
    files: ['**/*.spec.ts', 'e2e/**/*.ts', 'playwright*.ts'],
    rules: {
      '@typescript-eslint/no-explicit-any': 'off',
      '@typescript-eslint/no-non-null-assertion': 'off',
      // Host components declared inside tests may use inline templates and the default change detection.
      '@angular-eslint/component-max-inline-declarations': 'off',
      '@angular-eslint/prefer-on-push-component-change-detection': 'off',
      '@angular-eslint/component-selector': 'off',
      '@angular-eslint/directive-selector': 'off',
      // Playwright fixtures are declared as async ({}, use) => ...
      'no-empty-pattern': ['error', { allowObjectPatternsAsParameters: true }],
    },
  },
  ...boundaryConfigs,
);
