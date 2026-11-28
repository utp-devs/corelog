// ESLint rule: a feature must not depend on another feature, neither through static imports,
// re-exports, dynamic import() expressions nor relative paths that climb into a sibling feature.
// Shared code belongs in projects/core (models, services, stores, utilities) or projects/ui
// (components and pure helpers); routes that mix features are declared by the application.
import { dirname, resolve } from 'node:path';

const FEATURE_PATH = /projects[\/]features[\/]([^\/]+)[\/]/;
const FEATURE_SPEC = /^@corelog\/features\/([^/]+)/;

/** Feature that owns a file path, or null when the path is outside projects/features. */
function featureOfPath(path) {
  const match = FEATURE_PATH.exec(path.replace(/\\/g, '/'));
  return match ? match[1] : null;
}

export const noCrossFeature = {
  meta: {
    type: 'problem',
    docs: { description: 'Disallow importing another feature (static, re-export or dynamic).' },
    messages: {
      crossFeature:
        'A feature must not import another feature ({{from}} -> {{to}}). Share through core or ui.',
    },
    schema: [],
  },
  create(context) {
    const owner = featureOfPath(context.filename ?? context.getFilename());

    function check(node, source) {
      if (typeof source !== 'string' || !owner) return;
      let target = null;
      const named = FEATURE_SPEC.exec(source);
      if (named) {
        target = named[1];
      } else if (source.startsWith('.')) {
        const abs = resolve(dirname(context.filename ?? context.getFilename()), source);
        target = featureOfPath(abs);
      }
      if (target && target !== owner) {
        context.report({ node, messageId: 'crossFeature', data: { from: owner, to: target } });
      }
    }

    return {
      ImportDeclaration: (node) => check(node, node.source.value),
      ExportAllDeclaration: (node) => check(node, node.source.value),
      ExportNamedDeclaration: (node) => node.source && check(node, node.source.value),
      ImportExpression: (node) => {
        if (node.source.type === 'Literal') check(node, node.source.value);
      },
    };
  },
};

export default { rules: { 'no-cross-feature': noCrossFeature } };
