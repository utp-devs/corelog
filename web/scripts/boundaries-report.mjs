// Prints a markdown matrix of cross-layer and cross-feature imports under projects/.
// Usage: node scripts/boundaries-report.mjs [--selftest]
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join, resolve, relative, dirname, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const IMPORT_RE =
  /(?:\bimport|\bexport)\s[^'"`;]*?\sfrom\s*['"]([^'"]+)['"]|\bimport\s*['"]([^'"]+)['"]|\bimport\s*\(\s*['"]([^'"]+)['"]\s*\)/g;

/** Layer of a project-relative posix path: core, ui, features:<name>, app:<name> or null. */
export function layerOfPath(p) {
  const parts = p.split('/');
  if (parts[0] !== 'projects') return null;
  if (parts[1] === 'core') return 'core';
  if (parts[1] === 'ui') return 'ui';
  if (parts[1] === 'features')
    return parts[2] && parts[2] !== 'src' ? `features:${parts[2]}` : 'features';
  return `app:${parts[1]}`;
}

/** Layer targeted by an import specifier, or null for external packages. */
export function layerOfSpecifier(spec, fromFile) {
  if (spec.startsWith('@corelog/core')) return 'core';
  if (spec.startsWith('@corelog/ui')) return 'ui';
  if (spec.startsWith('@corelog/features')) {
    const name = spec.split('/')[2];
    return name ? `features:${name}` : 'features';
  }
  if (spec.startsWith('.')) {
    const abs = resolve(root, dirname(fromFile), spec);
    return layerOfPath(relative(root, abs).split(sep).join('/'));
  }
  return null;
}

const group = (layer) =>
  layer.startsWith('features') ? 'features' : layer.startsWith('app:') ? 'app' : layer;

export function scan(files) {
  const matrix = {};
  const crossFeature = [];
  for (const { path, text } of files) {
    const from = layerOfPath(path);
    if (!from) continue;
    for (const m of text.matchAll(IMPORT_RE)) {
      const spec = m[1] ?? m[2] ?? m[3];
      const to = layerOfSpecifier(spec, path);
      if (!to) continue;
      const key = `${group(from)}>${group(to)}`;
      matrix[key] = (matrix[key] ?? 0) + 1;
      if (from.startsWith('features:') && to.startsWith('features:') && from !== to) {
        crossFeature.push({ from, to, file: path, spec });
      }
    }
  }
  return { matrix, crossFeature };
}

function walk(dir, out = []) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walk(p, out);
    else if (p.endsWith('.ts') && !p.endsWith('.d.ts')) out.push(p);
  }
  return out;
}

function render({ matrix, crossFeature }) {
  const layers = ['core', 'ui', 'features', 'app'];
  const lines = [
    '## Importaciones entre capas',
    '',
    '| desde / hacia | ' + layers.join(' | ') + ' |',
    '|---|' + layers.map(() => '---|').join(''),
  ];
  for (const f of layers)
    lines.push(`| ${f} | ` + layers.map((t) => matrix[`${f}>${t}`] ?? 0).join(' | ') + ' |');
  const pairs = {};
  for (const c of crossFeature)
    pairs[`${c.from} -> ${c.to}`] = (pairs[`${c.from} -> ${c.to}`] ?? 0) + 1;
  lines.push(
    '',
    `## Acoplamiento entre features (${crossFeature.length} importaciones)`,
    '',
    '| origen -> destino | importaciones |',
    '|---|---|',
  );
  for (const [k, v] of Object.entries(pairs).sort((a, b) => b[1] - a[1]))
    lines.push(`| ${k} | ${v} |`);
  const byFile = {};
  for (const c of crossFeature) byFile[c.file] = (byFile[c.file] ?? 0) + 1;
  lines.push('', '## Principales archivos infractores', '');
  for (const [k, v] of Object.entries(byFile)
    .sort((a, b) => b[1] - a[1])
    .slice(0, 10))
    lines.push(`- ${k}: ${v}`);
  return lines.join('\n');
}

if (process.argv.includes('--selftest')) {
  const { matrix, crossFeature } = scan([
    {
      path: 'projects/core/src/a.ts',
      text: "import { X } from '@corelog/ui/avatar';\nimport y from 'rxjs';",
    },
    {
      path: 'projects/features/issues/src/b.ts',
      text: "import { A } from '@corelog/features/teams';\nconst l = () => import('@corelog/features/teams');\nexport { Z } from '@corelog/core';\nimport { Q } from './q';",
    },
    {
      path: 'projects/features/issues/src/sub/c.ts',
      text: "import { W } from '../../../teams/src/w';",
    },
  ]);
  const ok =
    matrix['core>ui'] === 1 &&
    matrix['features>features'] === 4 &&
    matrix['features>core'] === 1 &&
    crossFeature.length === 3 &&
    !matrix['core>core'];
  console.log(
    ok ? 'boundaries-report selftest passed' : `FAIL ${JSON.stringify({ matrix, crossFeature })}`,
  );
  process.exit(ok ? 0 : 1);
}

const files = walk(join(root, 'projects')).map((f) => ({
  path: relative(root, f).split(sep).join('/'),
  text: readFileSync(f, 'utf8'),
}));
console.log(render(scan(files.filter((f) => !f.path.endsWith('.spec.ts')))));
