# Fronteras de arquitectura del frontend

El espacio de trabajo `web/` se organiza en capas pensadas para poder separarlo en micro frontends. ESLint vigila las fronteras en cada ejecución de `npm run lint` (job `eslint` de CI).

## Capas y reglas

| Capa     | Ubicación                                                   | Puede importar              | No puede importar |
| -------- | ----------------------------------------------------------- | --------------------------- | ----------------- |
| core     | `projects/core` (`@corelog/core`)                           | solo paquetes externos      | ui, features      |
| ui       | `projects/ui/<nombre>` (`@corelog/ui/<nombre>`)             | core, otras piezas de ui    | features          |
| features | `projects/features/<nombre>` (`@corelog/features/<nombre>`) | core, ui, su propia feature | otras features    |
| apps     | `projects/portal`, `workspace`, `admin`                     | core, ui, features          | otras apps        |

Todas las reglas son errores y no tienen infracciones. Se definen en `web/eslint.config.js` (`boundaryConfigs`):

- Core, ui y apps usan `no-restricted-imports` de ESLint (resuelve los alias `@corelog/*` por nombre).
- Las features usan la regla propia `corelog-boundaries/no-cross-feature` (`web/scripts/cross-feature-rule.mjs`). Detecta importaciones estáticas, re-exportaciones, `import()` dinámicos (rutas con carga diferida) e importaciones relativas que salen de la feature hacia otra.

Cuando una pieza de una feature hace falta en otra, se mueve a la capa que corresponde:

- Componentes y helpers puros compartidos: `projects/ui/<nombre>` (con `src/public-api.ts` y su `ng-package.json`).
- Modelos, servicios de API, stores y utilidades: `projects/core`.
- Rutas que combinan dos features: se declaran en la app (`projects/workspace/src/app/app.routes.ts`), que puede importar cualquier feature.

## Comandos (desde `web/`)

- `npm run lint` y `npm run lint:fix`: reglas completas (ESLint recomendado, typescript-eslint, angular-eslint de TypeScript y plantillas, accesibilidad).
- `npm run lint:boundaries`: solo las reglas de fronteras. Termina con código de error si hay alguna infracción.
- `npm run lint:boundaries:selftest`: comprueba que las reglas se disparan con importaciones que las violan (core importando ui, ui importando features, features importando otra feature de forma estática, dinámica o relativa) y que las importaciones legales pasan; también comprueba que el informe cuenta bien.
- `npm run lint:boundaries:report`: matriz en markdown de importaciones entre capas y entre features. La sección de acoplamiento entre features debe quedar en 0 importaciones.

## Otras reglas relevantes

Errores: sin `template`/`styles` en línea en los componentes (excepto componentes anfitriones dentro de specs), selector con prefijo `app`, componentes standalone y `ChangeDetectionStrategy.OnPush`.
Advertencias (62 en la última ejecución de `npm run lint`): `prefer-inject`, `no-input-rename` y `no-output-native` por alias deliberados en la API del sistema de diseño, variables sin uso, y reglas de accesibilidad de plantillas que se irán corrigiendo.
