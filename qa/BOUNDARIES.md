# Fronteras de arquitectura del frontend

El espacio de trabajo `web/` se organiza en capas pensadas para poder separarlo en micro frontends. ESLint las vigila en cada ejecución de `npm run lint` (job `eslint` de CI).

## Capas y reglas

| Capa     | Ubicación                                                   | Puede importar              | No puede importar                                     |
| -------- | ----------------------------------------------------------- | --------------------------- | ----------------------------------------------------- |
| core     | `projects/core` (`@corelog/core`)                           | solo paquetes externos      | ui, features                                          |
| ui       | `projects/ui/<nombre>` (`@corelog/ui/<nombre>`)             | core, otras piezas de ui    | features                                              |
| features | `projects/features/<nombre>` (`@corelog/features/<nombre>`) | core, ui, su propia feature | otras features (compartir mediante contratos en core) |
| apps     | `projects/portal`, `workspace`, `admin`                     | core, ui, features          | otras apps                                            |

Las reglas usan `no-restricted-imports` de ESLint (sin plugins extra, resuelve los alias `@corelog/*` por nombre) y se definen en `web/eslint.config.js` (`boundaryConfigs`). Las fronteras entre core, ui y features son errores y hoy tienen 0 infracciones. El acoplamiento entre features es una advertencia mientras se reduce.

## Comandos (desde `web/`)

- `npm run lint` y `npm run lint:fix`: reglas completas (ESLint recomendado, typescript-eslint, angular-eslint de TypeScript y plantillas, accesibilidad).
- `npm run lint:boundaries`: solo las reglas de fronteras.
- `npm run lint:boundaries:selftest`: prueba que las reglas se disparan con importaciones que las violan (`core` importando `@corelog/ui/...`, ui importando features, etc.) y que el informe cuenta bien.
- `npm run lint:boundaries:report`: matriz en markdown de importaciones entre capas y entre features.

## Otras reglas relevantes

Errores: sin `template`/`styles` en línea en los componentes (excepto componentes anfitriones dentro de specs), selector con prefijo `app`, componentes standalone y `ChangeDetectionStrategy.OnPush`.
Advertencias: `prefer-inject`, `no-input-rename` (10) y `no-output-native` (4) por alias deliberados en la API del sistema de diseño, variables sin uso (10) y reglas de accesibilidad de plantillas (38) que se irán corrigiendo.

## Acoplamiento entre features (advertencia, 4 avisos de lint, 9 importaciones)

| Origen   | Destino                                                             | Importaciones                                                                      |
| -------- | ------------------------------------------------------------------- | ---------------------------------------------------------------------------------- |
| issues   | filters                                                             | 2 (formulario de guardar filtro y diálogo de suscripción)                          |
| profile  | integrations                                                        | 1 (sección de tokens de API)                                                       |
| projects | calendar                                                            | 1                                                                                  |
| projects | workflow, notification-settings, automation, import-export, reports | 5 rutas con carga diferida (`import()`), que el lint no detecta pero el informe sí |

Plan para llegar a cero:

1. Mover los componentes compartidos (`SaveFilterDialog`, `FilterSubscriptionDialog`, `ApiTokensSection`) a `ui` o a una pieza común de core.
2. Sustituir las rutas con carga diferida de `projects` por un registro de rutas en core que cada feature rellene, o moverlas a las apps.
3. Cuando el informe marque 0, subir la regla de features a `error` en `eslint.config.js`.
