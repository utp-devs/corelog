// Runs only the architectural boundary rules (no other lint rules).
// Usage: node scripts/lint-boundaries.mjs [--selftest]
import { ESLint } from 'eslint';
import tseslint from 'typescript-eslint';
import { boundaryConfigs } from '../eslint.config.js';

const options = {
  overrideConfigFile: true,
  overrideConfig: [
    {
      files: ['**/*.ts'],
      languageOptions: { parser: tseslint.parser },
      plugins: { '@typescript-eslint': tseslint.plugin },
      linterOptions: { reportUnusedDisableDirectives: 'off' },
    },
    ...boundaryConfigs,
  ],
};

if (process.argv.includes('--selftest')) {
  const eslint = new ESLint(options);
  const cases = [
    {
      file: 'projects/core/src/lib/__fixture__.ts',
      code: "import { Lozenge } from '@corelog/ui/lozenge';\n",
      expect: 'error',
    },
    {
      file: 'projects/core/src/lib/__fixture__.ts',
      code: "import { X } from '@corelog/features/issues';\n",
      expect: 'error',
    },
    {
      file: 'projects/ui/lozenge/src/__fixture__.ts',
      code: "import { X } from '@corelog/features/issues';\n",
      expect: 'error',
    },
    {
      file: 'projects/features/issues/src/__fixture__.ts',
      code: "import { X } from '@corelog/features/teams';\n",
      expect: 'error',
    },
    {
      file: 'projects/features/issues/src/__fixture__.ts',
      code: "const load = () => import('@corelog/features/teams');\n",
      expect: 'error',
    },
    {
      file: 'projects/features/issues/src/__fixture__.ts',
      code: "export { T } from '../../teams/src/t';\n",
      expect: 'error',
    },
    {
      file: 'projects/features/issues/src/__fixture__.ts',
      code: "const load = () => import('@corelog/features/issues');\nimport { C } from '../../../ui/chart-card';\n",
      expect: 'none',
    },
    {
      file: 'projects/features/issues/src/__fixture__.ts',
      code: "import { X } from '@corelog/core';\nimport { Y } from '@corelog/ui/lozenge';\nimport { Z } from '@corelog/features/issues';\n",
      expect: 'none',
    },
    {
      file: 'projects/ui/lozenge/src/__fixture__.ts',
      code: "import { X } from '@corelog/core';\nimport { Y } from '@corelog/ui/avatar';\n",
      expect: 'none',
    },
  ];
  let failed = 0;
  for (const c of cases) {
    const [res] = await eslint.lintText(c.code, { filePath: c.file });
    const sev = res.messages.some((m) => m.severity === 2)
      ? 'error'
      : res.messages.length
        ? 'warn'
        : 'none';
    const ok = sev === c.expect;
    if (!ok) failed++;
    console.log(`${ok ? 'ok  ' : 'FAIL'} ${c.file} expected=${c.expect} got=${sev}`);
  }
  if (failed) process.exit(1);
  console.log('boundary selftest passed');
} else {
  const eslint = new ESLint({ ...options, cwd: process.cwd() });
  const results = await eslint.lintFiles(['projects/**/*.ts']);
  const fmt = await eslint.loadFormatter('stylish');
  const out = await fmt.format(results);
  if (out) console.log(out);
  const errors = results.reduce((n, r) => n + r.errorCount, 0);
  const warnings = results.reduce((n, r) => n + r.warningCount, 0);
  console.log(`boundaries: ${errors} errors, ${warnings} warnings`);
  process.exit(errors ? 1 : 0);
}
