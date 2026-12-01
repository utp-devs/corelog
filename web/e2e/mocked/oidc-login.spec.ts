import { expect, test, type Page, type Route } from '@playwright/test';

// Sign-in with an identity provider request (the login route with `request`). Every API call is mocked:
// the flow is checked in the browser, without the API, a seeded account or the identity service.

const REQUEST = 'eyJwdXJwb3NlIjoib2lkYyJ9.c2lnbmF0dXJlXzEyMy1h';
const TOKEN = 'access-token-login';
const STORED_TOKEN = 'access-token-stored';
const EMAIL = 'ana@example.test';
const PASSWORD = 'clave-de-prueba';
const TOKEN_STORAGE_KEY = 'corelog.auth.token';

const USER = {
  id: '6f1c2a3e-9b7d-4c1e-8a2f-0d5e7b9c1a20',
  name: 'Ana Pérez',
  email: EMAIL,
  role: 'member',
  created_at: '2026-01-01T00:00:00Z',
  locale: 'es',
  pending_consents: [],
};

interface Options {
  /** `two-factor` makes the password login ask for a code. */
  readonly login?: 'password' | 'two-factor';
  /** Status of each successive POST /oidc/session. Defaults to 204 once the list is used up. */
  readonly sessionStatuses?: readonly number[];
}

interface Recorded {
  readonly loginBodies: Record<string, unknown>[];
  readonly twoFactorBodies: Record<string, unknown>[];
  /** Authorization header of each POST /oidc/session, in order. */
  readonly sessionAuth: string[];
}

function json(status: number, body: unknown) {
  return { status, contentType: 'application/json', body: JSON.stringify(body) };
}

async function mockApi(page: Page, options: Options = {}): Promise<Recorded> {
  const recorded: {
    loginBodies: Record<string, unknown>[];
    twoFactorBodies: Record<string, unknown>[];
    sessionAuth: string[];
  } = {
    loginBodies: [],
    twoFactorBodies: [],
    sessionAuth: [],
  };
  const statuses = [...(options.sessionStatuses ?? [])];

  // Registered first, so every specific route below takes precedence over it.
  await page.route('**/api/v1/**', (route: Route) =>
    route.fulfill(json(404, { error: { code: 'not_mocked', message: 'not mocked' } })),
  );
  await page.route('**/api/v1/auth/login', async (route: Route) => {
    recorded.loginBodies.push(route.request().postDataJSON() as Record<string, unknown>);
    const data =
      options.login === 'two-factor'
        ? { two_factor_required: true, challenge_token: 'challenge-1' }
        : { token: TOKEN, user: USER };
    await route.fulfill(json(200, { data }));
  });
  await page.route('**/api/v1/auth/login/2fa', async (route: Route) => {
    recorded.twoFactorBodies.push(route.request().postDataJSON() as Record<string, unknown>);
    await route.fulfill(json(200, { data: { token: TOKEN, user: USER } }));
  });
  await page.route('**/api/v1/users/me', (route: Route) =>
    route.fulfill(json(200, { data: USER })),
  );
  await page.route('**/oidc/session', (route: Route) => {
    recorded.sessionAuth.push(route.request().headers()['authorization'] ?? '');
    const status = statuses.shift() ?? 204;
    return status === 204
      ? route.fulfill({ status: 204 })
      : route.fulfill(json(status, { error: { code: 'refused', message: 'refused' } }));
  });
  // The authorization endpoint of the identity service: a stub page, so the navigation can be asserted.
  await page.route(/\/oidc\/authorize/, (route: Route) =>
    route.fulfill({
      status: 200,
      contentType: 'text/html',
      body: '<!doctype html><p>authorize stub</p>',
    }),
  );
  await page.route('**/workspace/**', (route: Route) =>
    route.fulfill({
      status: 200,
      contentType: 'text/html',
      body: '<!doctype html><p>workspace stub</p>',
    }),
  );
  return recorded;
}

/** Stores a session token before the app starts, as a previous sign-in would have. */
async function signedIn(page: Page): Promise<void> {
  await page.addInitScript(([key, token]) => window.localStorage.setItem(key, token), [
    TOKEN_STORAGE_KEY,
    STORED_TOKEN,
  ] as const);
}

async function signInWithPassword(page: Page): Promise<void> {
  await page.locator('input[type="email"]').fill(EMAIL);
  await page.locator('input[type="password"]').fill(PASSWORD);
  await page.locator('form button[type="submit"]').click();
}

function authorizeRequest(page: Page): string | null {
  const current = new URL(page.url());
  if (current.pathname !== '/oidc/authorize') return null;
  return current.searchParams.get('request');
}

test.describe('sign-in with an identity provider request', () => {
  test('signs in, starts the session and resumes the flow at the authorize endpoint', async ({
    page,
  }) => {
    const recorded = await mockApi(page);
    await page.goto(`/login?request=${REQUEST}`);

    await signInWithPassword(page);
    await page.waitForURL((url) => url.pathname === '/oidc/authorize');

    expect(authorizeRequest(page)).toBe(REQUEST);
    expect(recorded.loginBodies).toEqual([{ email: EMAIL, password: PASSWORD }]);
    expect(recorded.sessionAuth).toEqual([`Bearer ${TOKEN}`]);
  });

  test('skips the credentials form when the user is already signed in', async ({ page }) => {
    await signedIn(page);
    const recorded = await mockApi(page);
    await page.goto(`/login?request=${REQUEST}`);

    await page.waitForURL((url) => url.pathname === '/oidc/authorize');
    expect(authorizeRequest(page)).toBe(REQUEST);
    expect(recorded.loginBodies).toEqual([]);
    expect(recorded.sessionAuth).toEqual([`Bearer ${STORED_TOKEN}`]);
  });

  test('continues after the second step of the password login', async ({ page }) => {
    const recorded = await mockApi(page, { login: 'two-factor' });
    await page.goto(`/login?request=${REQUEST}`);

    await signInWithPassword(page);
    const code = page.locator('[data-testid="two-factor-code"]');
    await expect(code).toBeVisible();
    expect(recorded.sessionAuth).toEqual([]);

    await code.fill('123456');
    await page.locator('[data-testid="two-factor-step"] button[type="submit"]').click();
    await page.waitForURL((url) => url.pathname === '/oidc/authorize');

    expect(recorded.twoFactorBodies).toEqual([{ challenge_token: 'challenge-1', code: '123456' }]);
    expect(authorizeRequest(page)).toBe(REQUEST);
    expect(recorded.sessionAuth).toEqual([`Bearer ${TOKEN}`]);
  });

  test('ignores a malformed request and signs in as usual', async ({ page }) => {
    const recorded = await mockApi(page);
    await page.goto('/login?request=not%20a%20valid%20value');

    await signInWithPassword(page);
    await page.waitForURL((url) => url.pathname === '/workspace/');

    expect(recorded.sessionAuth).toEqual([]);
    expect(page.url()).not.toContain('/oidc/');
  });

  test('shows a Spanish message with a retry when the session is refused, then continues', async ({
    page,
  }) => {
    await signedIn(page);
    const recorded = await mockApi(page, { sessionStatuses: [403, 503] });
    await page.goto(`/login?request=${REQUEST}`);

    const alert = page.getByRole('alert').filter({ hasText: 'No se pudo iniciar la sesión' });
    await expect(alert).toBeVisible();
    const retry = page.getByTestId('oidc-retry').getByRole('button', { name: 'Reintentar' });
    await expect(retry).toBeFocused();

    await retry.click();
    await expect(
      page.getByRole('alert').filter({ hasText: 'problema del servidor' }),
    ).toBeVisible();
    await page.getByTestId('oidc-retry').getByRole('button', { name: 'Reintentar' }).click();

    await page.waitForURL((url) => url.pathname === '/oidc/authorize');
    expect(authorizeRequest(page)).toBe(REQUEST);
    expect(recorded.sessionAuth).toHaveLength(3);
  });

  test('asks for the credentials again when the stored session is refused', async ({ page }) => {
    await signedIn(page);
    await mockApi(page, { sessionStatuses: [401] });
    await page.goto(`/login?request=${REQUEST}`);

    await expect(page.locator('input[type="email"]')).toBeVisible();
    await expect(
      page.getByRole('alert').filter({ hasText: 'Tu sesión ha caducado' }),
    ).toBeVisible();
  });
});
