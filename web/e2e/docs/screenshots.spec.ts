import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  expect,
  request,
  test,
  type APIRequestContext,
  type Browser,
  type BrowserContext,
  type BrowserContextOptions,
  type Locator,
  type Page,
} from '@playwright/test';

import { readE2eEnv } from '../lib/env.ts';
import { appPath } from '../lib/paths.ts';
import { THEME_STORAGE_KEY, buildStorageState } from '../lib/storage-state.ts';
import { waitForImages, waitForReady } from '../lib/wait.ts';

// Documentation screenshots for docs/guia-usuario.md. Run with `npm run docs:screenshots` (see the guide).
// Not part of the regression suite: it has its own config and writes PNG files into docs/assets/guia.
// Data comes from the seeded demo organization "acme" (seed scenario e2e). Whatever a capture needs to create
// (webhook, rule, event) is created through the API and deleted again before the test ends.

const OUT_DIR = fileURLToPath(new URL('../../../docs/assets/guia/', import.meta.url));
const env = readE2eEnv();

/** Storage state with only the stored token (and organization): the shape Playwright expects. */
function loginState(token: string, orgId?: string): BrowserContextOptions['storageState'] {
  return buildStorageState(
    baseURL,
    token,
    orgId,
  ) as unknown as BrowserContextOptions['storageState'];
}
const baseURL = process.env['E2E_BASE_URL'] || 'http://localhost:5173';
const PROJECT = 'SCRUM';

type Role = 'owner' | 'admin';
const ACCOUNTS: Record<Role, { email: string; org: string }> = {
  owner: { email: 'owner@corelog.test', org: 'acme' },
  admin: { email: 'admin@corelog.local', org: 'corelog' },
};

interface Session {
  readonly token: string;
  readonly orgId: string;
}

const sessions = new Map<Role, Session>();

async function anonymousApi(): Promise<APIRequestContext> {
  return request.newContext({ baseURL: `${env.apiURL}/` });
}

/** Logs the seeded account in through the API and resolves its organization. */
async function session(role: Role): Promise<Session> {
  const cached = sessions.get(role);
  if (cached) return cached;
  const api = await anonymousApi();
  try {
    const login = await api.post('auth/login', {
      data: { email: ACCOUNTS[role].email, password: env.password },
    });
    expect(login.status(), `login of ${role}`).toBe(200);
    const token = ((await login.json()) as { data: { token: string } }).data.token;
    const orgs = await api.get('organizations', { headers: { Authorization: `Bearer ${token}` } });
    const list = ((await orgs.json()) as { data: Array<{ id: string; slug: string }> }).data;
    const org = list.find((item) => item.slug === ACCOUNTS[role].org);
    if (!org) throw new Error(`organization ${ACCOUNTS[role].org} not found: run the e2e seed`);
    const created = { token, orgId: org.id };
    sessions.set(role, created);
    return created;
  } finally {
    await api.dispose();
  }
}

async function authedApi(role: Role): Promise<APIRequestContext> {
  const { token } = await session(role);
  return request.newContext({
    baseURL: `${env.apiURL}/`,
    extraHTTPHeaders: { Authorization: `Bearer ${token}`, Accept: 'application/json' },
  });
}

interface OpenOptions {
  readonly dark?: boolean;
  readonly userAgent?: string;
}

async function openContext(
  browser: Browser,
  role: Role | null,
  options: OpenOptions = {},
): Promise<BrowserContext> {
  const logged = role ? await session(role) : null;
  const context = await browser.newContext({
    baseURL,
    viewport: { width: 1440, height: 900 },
    deviceScaleFactor: 1,
    locale: 'es-ES',
    timezoneId: 'UTC',
    colorScheme: options.dark ? 'dark' : 'light',
    userAgent: options.userAgent,
    storageState: logged ? loginState(logged.token, logged.orgId) : undefined,
    reducedMotion: 'reduce',
  });
  await context.addInitScript(
    ([key, theme]) => {
      window.localStorage.setItem(key, theme);
      // The seeded accounts have no verified email: keep the reminder out of the captures.
      window.sessionStorage.setItem('corelog.verify-email-banner.dismissed', '1');
    },
    [THEME_STORAGE_KEY, options.dark ? 'dark' : 'light'] as const,
  );
  return context;
}

async function settle(page: Page): Promise<void> {
  await waitForReady(page);
  await waitForImages(page);
  // Spinners and skeletons must be gone before a capture.
  await expect(page.locator('p-progressspinner, .p-skeleton, [aria-busy="true"]')).toHaveCount(0, {
    timeout: 15_000,
  });
  await page.waitForTimeout(500);
}

let encoder: Page | null = null;

/** Re-encodes a PNG buffer as WebP in the browser (keeps every capture well under 250 KB, no extra tooling). */
async function toWebp(browser: Browser, png: Buffer): Promise<Buffer> {
  if (!encoder) encoder = await (await browser.newContext()).newPage();
  const base64 = await encoder.evaluate(async (data: string) => {
    const image = new Image();
    image.src = `data:image/png;base64,${data}`;
    await image.decode();
    const canvas = document.createElement('canvas');
    canvas.width = image.naturalWidth;
    canvas.height = image.naturalHeight;
    canvas.getContext('2d')?.drawImage(image, 0, 0);
    const blob = await new Promise<Blob | null>((resolve) =>
      canvas.toBlob(resolve, 'image/webp', 0.86),
    );
    if (!blob) throw new Error('webp encoding failed');
    const bytes = new Uint8Array(await blob.arrayBuffer());
    let binary = '';
    for (const byte of bytes) binary += String.fromCharCode(byte);
    return btoa(binary);
  }, png.toString('base64'));
  return Buffer.from(base64, 'base64');
}

/** Saves the viewport (or one element) as docs/assets/guia/<name>.webp. */
async function shoot(page: Page, name: string, clip?: Locator): Promise<void> {
  mkdirSync(OUT_DIR, { recursive: true });
  const png = clip
    ? await clip.screenshot({ animations: 'disabled' })
    : await page.screenshot({ animations: 'disabled' });
  const webp = await toWebp(page.context().browser() as Browser, png);
  writeFileSync(path.join(OUT_DIR, `${name}.webp`), webp);
  if (webp.length > 250_000) throw new Error(`${name}.webp is ${webp.length} bytes (limit 250000)`);
}

/** Hides rows and cards that belong to leftovers of automated test runs (names start with "e2e-"). */
async function hideTestLeftovers(page: Page, extra: string[] = []): Promise<void> {
  await page.evaluate(
    (needles: string[]) => {
      const rows = document.querySelectorAll<HTMLElement>('tbody tr, [role="row"], li');
      for (const row of Array.from(rows)) {
        const text = row.textContent ?? '';
        if (needles.some((needle) => text.includes(needle))) row.style.display = 'none';
      }
    },
    ['e2e-', ...extra],
  );
}

/** Scrolls the page and every scrolled container back to the top (focus on a field may have moved them). */
async function scrollToTop(page: Page): Promise<void> {
  await page.evaluate(() => {
    window.scrollTo(0, 0);
    for (const element of Array.from(document.querySelectorAll<HTMLElement>('*'))) {
      if (element.scrollTop > 0) element.scrollTop = 0;
    }
  });
}

async function visit(page: Page, route: string, ready?: Locator): Promise<void> {
  await page.goto(appPath(route));
  await expect(page.getByRole('main')).toBeVisible();
  if (ready) await expect(ready.first()).toBeVisible();
  await settle(page);
}

test.describe.configure({ mode: 'serial' });

test.describe('capturas de la guía de usuario', () => {
  test('acceso: inicio de sesión y registro', async ({ browser }) => {
    const context = await openContext(browser, null);
    const page = await context.newPage();
    await page.goto('/login');
    await expect(page.getByRole('button', { name: /Iniciar sesión|Entrar/ }).first()).toBeVisible();
    await settle(page);
    await shoot(page, 'inicio-de-sesion');

    await page.goto('/register');
    await expect(page.getByLabel(/^Nombres/)).toBeVisible();
    await settle(page);
    await shoot(page, 'registro-datos');
    await page.getByLabel(/^Nombres/).fill('Ana');
    await page.getByLabel(/^Apellidos/).fill('Torres');
    await page.getByLabel(/^Teléfono/).fill('+51 912 345 678');
    await page.getByTestId('register-next').click();
    await page.getByTestId('register-step-2').waitFor({ state: 'visible' });
    await page.getByLabel('Correo electrónico').fill('ana@example.com');
    await page.getByLabel(/^Contraseña/).fill('Ejemplo-12345');
    await page.getByLabel(/^Confirmar contraseña/).fill('Ejemplo-12345');
    await page.getByTestId('register-next').click();
    await page.getByTestId('register-step-3').waitFor({ state: 'visible' });
    await page.waitForTimeout(600);
    await shoot(page, 'registro-consentimientos');
    await context.close();
  });
  test('organización, proyectos y tablero', async ({ browser }) => {
    const context = await openContext(browser, 'owner');
    const page = await context.newPage();
    await visit(page, '/organization/overview');
    // The recent-activity card lists the traces of capture runs: leave it out of the picture.
    await page.getByRole('heading', { name: 'Actividad reciente' }).evaluate((heading) => {
      let card: Element = heading;
      while (
        card.parentElement &&
        !(card.parentElement.textContent ?? '').includes('Administración')
      ) {
        card = card.parentElement;
      }
      (card as HTMLElement).style.display = 'none';
    });
    await shoot(page, 'organizacion-resumen');
    await visit(page, '/projects', page.getByText('Proyecto Scrum').first());
    await hideTestLeftovers(page);
    await shoot(page, 'proyectos-lista');
    await visit(page, `/projects/${PROJECT}/board`, page.getByTestId(/^kanban-card-/));
    await shoot(page, 'tablero');
    await visit(page, `/projects/${PROJECT}/backlog`);
    await expect(page.getByTestId(/^backlog-row-/).first()).toBeVisible();
    await shoot(page, 'backlog');
    await context.close();
  });

  test('incidencia y búsqueda avanzada', async ({ browser }) => {
    const context = await openContext(browser, 'owner');
    const page = await context.newPage();
    await visit(page, `/browse/${PROJECT}-3`);
    await shoot(page, 'incidencia');
    await page.goto(appPath('/issues'));
    await page.getByRole('button', { name: 'Avanzado' }).click();
    const editor = page.getByRole('textbox', { name: 'Consulta avanzada' });
    await editor.fill('project = SCRUM AND statusCategory != done ORDER BY priority DESC');
    await page.getByTestId('run-query').click();
    await expect(page.getByTestId('result-count')).toContainText(/incidencia/);
    await settle(page);
    await shoot(page, 'busqueda-coreql');
    await context.close();
  });
  test('informes y paneles', async ({ browser }) => {
    const context = await openContext(browser, 'owner');
    const page = await context.newPage();
    await visit(page, `/projects/${PROJECT}/reports`, page.getByTestId('reports-hub'));
    await shoot(page, 'informes-centro');
    await visit(page, `/projects/${PROJECT}/reports/burndown`, page.getByTestId('report-params'));
    await shoot(page, 'informe-burndown');
    const api = await authedApi('owner');
    const dashboards = (
      (await (await api.get('dashboards')).json()) as {
        data: Array<{ id: string; is_default: boolean }>;
      }
    ).data;
    await api.dispose();
    const mine = dashboards.find((item) => item.is_default) ?? dashboards[0];
    if (!mine) throw new Error('the owner has no dashboard');
    await visit(page, `/dashboards/${mine.id}`, page.getByTestId(/^gadget-/));
    // Gadgets that list leftovers of automated test runs are left out of the picture.
    await page.evaluate(() => {
      for (const gadget of Array.from(
        document.querySelectorAll<HTMLElement>('[data-testid^="gadget-"]'),
      )) {
        if ((gadget.textContent ?? '').includes('e2e-')) gadget.style.display = 'none';
      }
    });
    await settle(page);
    await shoot(page, 'paneles');
    await context.close();
  });

  test('hoja de ruta y calendario con datos de ejemplo', async ({ browser }) => {
    const context = await openContext(browser, 'owner');
    const page = await context.newPage();
    const api = await authedApi('owner');
    const eventIds: string[] = [];
    let epic: { id: string; start_date: string | null; due_date: string | null } | null = null;
    try {
      // The seeded epic has no dates: give it some for the picture and restore it afterwards.
      const found = await api.get(`issues/${PROJECT}-1`);
      epic = (
        (await found.json()) as {
          data: { id: string; start_date: string | null; due_date: string | null };
        }
      ).data;
      const day = (offset: number): string =>
        new Date(Date.now() + offset * 86_400_000).toISOString().slice(0, 10);
      const patched = await api.patch(`issues/${epic.id}`, {
        data: { start_date: day(-20), due_date: day(40) },
      });
      expect(patched.status(), 'date the epic').toBe(200);
      await visit(
        page,
        `/projects/${PROJECT}/roadmap`,
        page.getByRole('heading', { name: 'Hoja de ruta', level: 1 }),
      );
      await expect(page.getByTestId(/^timeline-bar-/).first()).toBeVisible();
      await shoot(page, 'hoja-de-ruta');

      // A few events in the current week (Monday to Thursday).
      const now = new Date();
      const monday = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate()));
      monday.setUTCDate(monday.getUTCDate() - ((monday.getUTCDay() + 6) % 7));
      const at = (dayOffset: number, hour: number, minutes = 0): string => {
        const date = new Date(monday);
        date.setUTCDate(date.getUTCDate() + dayOffset);
        date.setUTCHours(hour, minutes, 0, 0);
        return date.toISOString();
      };
      const events = [
        {
          title: 'Planificación del sprint',
          starts_at: at(0, 9),
          ends_at: at(0, 11),
          color: 'blue',
        },
        {
          title: 'Revisión de diseño',
          starts_at: at(1, 12),
          ends_at: at(1, 13, 30),
          color: 'purple',
        },
        {
          title: 'Sincronización diaria',
          starts_at: at(2, 8),
          ends_at: at(2, 8, 30),
          color: 'green',
        },
        { title: 'Demo con el cliente', starts_at: at(3, 14), ends_at: at(3, 15), color: 'orange' },
      ];
      for (const event of events) {
        const created = await api.post('calendar/events', {
          data: { ...event, visibility: 'private', timezone: 'UTC' },
        });
        expect(created.status(), 'create event').toBe(201);
        eventIds.push(((await created.json()) as { data: { id: string } }).data.id);
      }
      await visit(page, '/calendar', page.getByTestId('calendar-view'));
      await page.getByRole('button', { name: 'Semana', exact: true }).click();
      await expect(page.getByText('Planificación del sprint').first()).toBeVisible();
      await settle(page);
      await shoot(page, 'calendario-semana');
    } finally {
      for (const id of eventIds) await api.delete(`calendar/events/${id}`);
      if (epic) {
        await api.patch(`issues/${epic.id}`, {
          data: { start_date: epic.start_date, due_date: epic.due_date },
        });
      }
      await api.dispose();
      await context.close();
    }
  });

  test('apuntes personales', async ({ browser }) => {
    const context = await openContext(browser, 'owner');
    const page = await context.newPage();
    const api = await authedApi('owner');
    const ids: string[] = [];
    const notes = [
      {
        title: 'Preparar la demo del sprint',
        body: 'Revisar el tablero y confirmar el alcance con el equipo.',
        color: 'yellow',
        tags: ['sprint'],
        pinned: true,
      },
      {
        title: 'Ideas para la retrospectiva',
        body: 'Qué funcionó, qué mejorar y acuerdos para el próximo sprint.',
        color: 'blue',
        tags: ['equipo'],
      },
      {
        title: 'Pendientes de la semana',
        body: 'Actualizar la hoja de ruta y cerrar las incidencias resueltas.',
        color: 'green',
        tags: [],
      },
    ];
    try {
      for (const note of notes) {
        const created = await api.post('notes', { data: note });
        expect(created.status()).toBe(201);
        ids.push(((await created.json()) as { data: { id: string } }).data.id);
      }
      await visit(page, '/notes', page.getByTestId('note-card'));
      await shoot(page, 'apuntes');
    } finally {
      for (const id of ids) await api.delete(`notes/${id}`);
      await api.dispose();
      await context.close();
    }
  });
  test('cuenta: tokens, seguridad, alerta de inicio de sesión y avisos', async ({ browser }) => {
    const anonymous = await anonymousApi();
    const suffix = Math.random().toString(36).slice(2, 10);
    const email = `ana.torres.${suffix}@corelog.test`;
    const password = env.password ?? '';
    let token = '';
    let orgId = '';
    try {
      const documents = await anonymous.get('legal/documents');
      const legal = (
        (await documents.json()) as {
          data: Array<{ slug: string; version: number; required: boolean }>;
        }
      ).data;
      const registered = await anonymous.post('auth/register', {
        data: {
          first_name: 'Ana',
          last_name: 'Torres',
          email,
          password,
          password_confirmation: password,
          consents: legal
            .filter((doc) => doc.required)
            .map((doc) => ({ slug: doc.slug, version: doc.version })),
        },
      });
      expect(registered.status(), 'register').toBe(201);
      const login = await anonymous.post('auth/login', { data: { email, password } });
      token = ((await login.json()) as { data: { token: string } }).data.token;
      const auth = { Authorization: `Bearer ${token}` };
      // The account needs an organization to reach the workspace: it creates one and deletes it at the end.
      const org = await anonymous.post('organizations', {
        headers: auth,
        data: { name: 'Equipo de ejemplo', slug: `ejemplo-${suffix}` },
      });
      expect(org.status(), 'create organization').toBe(201);
      orgId = ((await org.json()) as { data: { id: string } }).data.id;

      // Two tokens, one of them revoked, so the toggle has something to show.
      const created: string[] = [];
      for (const name of ['Integración con el CI', 'Script de reportes']) {
        const response = await anonymous.post('me/api-tokens', {
          headers: auth,
          data: { name, scopes: name.startsWith('Script') ? ['read'] : ['read', 'write'] },
        });
        expect(response.status(), 'create token').toBe(201);
        created.push(((await response.json()) as { data: { id: string } }).data.id);
      }
      const revoked = await anonymous.delete(`me/api-tokens/${created[1]}`, { headers: auth });
      expect(revoked.status(), 'revoke token').toBeLessThan(300);

      const context = await browser.newContext({
        baseURL,
        viewport: { width: 1440, height: 900 },
        locale: 'es-ES',
        timezoneId: 'UTC',
        reducedMotion: 'reduce',
        storageState: loginState(token, orgId),
      });
      await context.addInitScript(() => {
        window.localStorage.setItem('corelog.theme', 'light');
        window.sessionStorage.setItem('corelog.verify-email-banner.dismissed', '1');
      });
      const page = await context.newPage();
      await visit(page, '/profile/tokens', page.getByTestId('token-new'));
      await shoot(page, 'perfil-tokens');
      await page.locator('label.api-tokens__toggle').click();
      await expect(page.getByTestId('token-item').filter({ hasText: 'Revocado' })).toBeVisible();
      await settle(page);
      await shoot(page, 'perfil-tokens-revocados');

      await visit(page, '/profile/notifications', page.getByRole('combobox', { name: 'Correo' }));
      await shoot(page, 'preferencias-de-notificacion');

      // Real new-login alert: the page keeps its live stream open while the same account signs in from another browser.
      await visit(page, '/profile/security');
      const second = await anonymous.post('auth/login', {
        data: { email, password },
        headers: {
          'User-Agent':
            'Mozilla/5.0 (Macintosh; Intel Mac OS X 14_5) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15',
        },
      });
      expect(second.status(), 'second login').toBe(200);
      const alert = page.getByTestId('security-alert');
      await expect(alert).toBeVisible({ timeout: 30_000 });
      await settle(page);
      await shoot(page, 'alerta-nuevo-inicio-de-sesion');
      await page.reload();
      const sessionsHeading = page.getByRole('heading', { name: /Sesiones/ }).first();
      await expect(sessionsHeading).toBeVisible();
      await sessionsHeading.evaluate((el) => el.scrollIntoView({ block: 'start' }));
      await settle(page);
      await shoot(page, 'perfil-seguridad-sesiones');
      await context.close();
    } finally {
      if (token && orgId) {
        await anonymous.delete(`organizations/${orgId}`, {
          headers: { Authorization: `Bearer ${token}` },
        });
      }
      if (token) {
        await anonymous.post('users/me/deactivate', {
          headers: { Authorization: `Bearer ${token}` },
          data: { password },
        });
      }
      await anonymous.dispose();
    }
  });
  test('integraciones: webhooks y automatización', async ({ browser }) => {
    const context = await openContext(browser, 'owner');
    const page = await context.newPage();
    const api = await authedApi('owner');
    const { orgId } = await session('owner');
    const project = (
      (await (
        await api.get(`projects/${PROJECT}`, { params: { organization_id: orgId } })
      ).json()) as {
        data: { id: string };
      }
    ).data;
    let webhookId = '';
    let ruleId = '';
    try {
      const hook = await api.post(`organizations/${orgId}/webhooks`, {
        data: {
          name: 'Avisos al canal de ingeniería',
          url: 'https://hooks.example.com/corelog/ingenieria',
          events: ['issue.created', 'issue.transitioned', 'comment.created'],
          enabled: true,
        },
      });
      expect(hook.status(), 'create webhook').toBe(201);
      webhookId = ((await hook.json()) as { data: { id: string } }).data.id;
      await visit(page, '/organization/webhooks', page.getByTestId('webhook-item'));
      await shoot(page, 'webhooks-lista');
      await page.getByTestId('webhook-new').getByRole('button').click();
      const dialog = page.getByRole('dialog');
      await expect(dialog).toBeVisible();
      await page.getByTestId('webhook-name').fill('Resumen de lanzamientos');
      await page.getByTestId('webhook-url').fill('https://hooks.example.com/corelog/lanzamientos');
      await page.getByTestId('webhook-event-all').uncheck();
      await expect(page.getByText('Elige al menos un evento')).toBeVisible();
      await page.getByRole('checkbox', { name: 'Se crea una incidencia' }).check();
      await page.getByRole('checkbox', { name: 'Cambia de estado' }).check();
      await page.getByRole('checkbox', { name: 'Se añade un comentario' }).check();
      await expect(page.getByText('Elige al menos un evento')).toHaveCount(0);
      await page.waitForTimeout(400);
      await shoot(page, 'webhooks-dialogo');

      const rule = await api.post(`projects/${project.id}/automation-rules`, {
        data: {
          name: 'Comentar al crear una incidencia',
          enabled: true,
          trigger: { type: 'issue_created' },
          conditions: [],
          actions: [
            {
              type: 'add_comment',
              text: 'Gracias por el reporte {{issue.key}}, el equipo lo revisará.',
            },
          ],
        },
      });
      expect(rule.status(), 'create rule').toBe(201);
      ruleId = ((await rule.json()) as { data: { id: string } }).data.id;
      await visit(page, `/projects/${PROJECT}/settings/automation`, page.getByTestId('rule-item'));
      await shoot(page, 'automatizacion-reglas');
      await visit(
        page,
        `/projects/${PROJECT}/settings/automation/new`,
        page.getByTestId('rule-name'),
      );
      await page.getByTestId('rule-action-text').fill('Revisar {{issue.key}} hoy. ');
      await page.getByTestId('rule-name').fill('Etiquetar errores críticos');
      await page.waitForTimeout(300);
      await scrollToTop(page);
      await page.waitForTimeout(200);
      await shoot(page, 'automatizacion-constructor');
    } finally {
      if (ruleId) await api.delete(`automation-rules/${ruleId}`);
      if (webhookId) await api.delete(`organizations/${orgId}/webhooks/${webhookId}`);
      await api.dispose();
      await context.close();
    }
  });

  test('ajustes del proyecto, auditoría y atajos', async ({ browser }, testInfo) => {
    const context = await openContext(browser, 'owner');
    const page = await context.newPage();
    await visit(
      page,
      `/projects/${PROJECT}/settings/notifications`,
      page.getByTestId('scheme-save'),
    );
    await shoot(page, 'esquema-de-notificaciones');

    const csv = testInfo.outputPath('incidencias-ejemplo.csv');
    writeFileSync(
      csv,
      [
        'Titulo,Prioridad,Etiquetas',
        'Formulario de contacto,High,web',
        'Página de precios,Low,web;diseño',
      ].join('\n'),
      'utf8',
    );
    await visit(page, `/projects/${PROJECT}/settings/import`, page.getByTestId('import-drop'));
    await page.getByTestId('import-file').setInputFiles(csv);
    await expect(page.getByTestId('import-step-map')).toBeVisible();
    await page.getByTestId('mapping-select-0').selectOption('summary');
    await page.getByTestId('mapping-select-1').selectOption('priority');
    await page.getByTestId('mapping-select-2').selectOption('labels');
    await settle(page);
    await shoot(page, 'importacion-mapeo');

    await visit(page, `/projects/${PROJECT}/settings/export`);
    await shoot(page, 'exportacion');
    await visit(page, '/organization/audit');
    // The log also holds the traces of automated runs: show only issue edits for a readable picture.
    await page.getByTestId('audit-action').fill('issue.updated');
    await page.getByTestId('audit-apply').getByRole('button').click();
    await expect(page.getByTestId('audit-row').first()).toBeVisible();
    await settle(page);
    await shoot(page, 'auditoria');

    await visit(page, `/projects/${PROJECT}/board`, page.getByTestId(/^kanban-card-/));
    const palette = page.getByRole('dialog', { name: 'Paleta de comandos' });
    await expect(async () => {
      await page.locator('body').click({ position: { x: 5, y: 5 } });
      await page.keyboard.press('Control+K');
      await expect(palette).toBeVisible({ timeout: 1000 });
    }).toPass();
    await page.waitForTimeout(400);
    await shoot(page, 'paleta-de-comandos');
    await page.keyboard.press('Escape');
    await expect(palette).toBeHidden();
    const shortcuts = page.getByRole('dialog', { name: 'Atajos de teclado' });
    await expect(async () => {
      await page.locator('body').click({ position: { x: 5, y: 5 } });
      await page.keyboard.type('?');
      await expect(shortcuts).toBeVisible({ timeout: 1000 });
    }).toPass();
    await page.waitForTimeout(400);
    await shoot(page, 'atajos-de-teclado');
    await context.close();
  });

  test('administración de la plataforma', async ({ browser }) => {
    const context = await openContext(browser, 'admin');
    const page = await context.newPage();
    await visit(page, '/organization/email-outbox');
    await shoot(page, 'plataforma-bandeja-de-correo');
    await visit(page, '/organization/jobs');
    await shoot(page, 'plataforma-tareas-programadas');
    await context.close();
  });

  test('tema oscuro', async ({ browser }) => {
    const context = await openContext(browser, 'owner', { dark: true });
    const page = await context.newPage();
    await visit(page, `/projects/${PROJECT}/board`, page.getByTestId(/^kanban-card-/));
    await shoot(page, 'tablero-oscuro');
    await visit(page, `/browse/${PROJECT}-3`);
    await shoot(page, 'incidencia-oscuro');
    await visit(page, `/projects/${PROJECT}/reports/burndown`, page.getByTestId('report-params'));
    await shoot(page, 'informe-burndown-oscuro');
    await context.close();
  });
});
