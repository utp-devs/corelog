import { provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, Router, convertToParamMap, provideRouter } from '@angular/router';
import {
  API_URL,
  AuthStore,
  ConsentStore,
  HOME_URL,
  LOCATION_ASSIGN,
  SessionService,
} from '@corelog/core';
import { vi } from 'vitest';

import { LoginPage } from './login-page';

const REQUEST = 'eyJwdXJwb3NlIjoib2lkYyJ9.c2lnbmF0dXJl';
const ORIGIN = window.location.origin;
const SESSION_URL = `${ORIGIN}/oidc/session`;
const AUTHORIZE_URL = `${ORIGIN}/oidc/authorize?request=${REQUEST}`;

interface Harness {
  fixture: ComponentFixture<LoginPage>;
  el: HTMLElement;
  http: HttpTestingController;
  assign: ReturnType<typeof vi.fn<(url: string) => void>>;
  router: Router;
  auth: {
    login: ReturnType<typeof vi.fn>;
    completeTwoFactor: ReturnType<typeof vi.fn>;
    logout: ReturnType<typeof vi.fn>;
    twoFactorChallenge: ReturnType<typeof signal<string | null>>;
  };
  token: ReturnType<typeof signal<string | null>>;
  pending: ReturnType<typeof signal<boolean>>;
}

/** Renders the sign-in page. `signedIn` seeds a stored session; `challenge` makes the first login ask for a code. */
function setup(
  options: { request?: string; signedIn?: boolean; challenge?: boolean; pending?: boolean } = {},
): Harness {
  const token = signal<string | null>(options.signedIn ? 'stored-token' : null);
  const twoFactorChallenge = signal<string | null>(null);
  const pending = signal(options.pending ?? false);
  const auth = {
    login: vi.fn(async () => {
      if (options.challenge) {
        twoFactorChallenge.set('challenge-1');
      } else {
        token.set('login-token');
      }
    }),
    completeTwoFactor: vi.fn(async () => {
      twoFactorChallenge.set(null);
      token.set('login-token');
    }),
    logout: vi.fn(() => {
      token.set(null);
    }),
    twoFactorChallenge,
  };
  const assign = vi.fn<(url: string) => void>();
  const query: Record<string, string> = options.request ? { request: options.request } : {};

  TestBed.configureTestingModule({
    imports: [LoginPage],
    providers: [
      provideRouter([]),
      provideHttpClient(withXhr()),
      provideHttpClientTesting(),
      { provide: API_URL, useValue: '/api/v1' },
      {
        provide: ActivatedRoute,
        useValue: { snapshot: { queryParamMap: convertToParamMap(query) } },
      },
      { provide: AuthStore, useValue: auth },
      {
        provide: SessionService,
        useValue: { token: () => token(), isAuthenticated: () => token() !== null },
      },
      { provide: ConsentStore, useValue: { hasPending: pending } },
      { provide: LOCATION_ASSIGN, useValue: assign },
      { provide: HOME_URL, useValue: '/workspace/' },
    ],
  });
  const router = TestBed.inject(Router);
  vi.spyOn(router, 'navigateByUrl').mockResolvedValue(true);
  const fixture = TestBed.createComponent(LoginPage);
  fixture.detectChanges();
  return {
    fixture,
    el: fixture.nativeElement as HTMLElement,
    http: TestBed.inject(HttpTestingController),
    assign,
    router,
    auth,
    token,
    pending,
  };
}

function fillCredentials(el: HTMLElement): void {
  const email = el.querySelector<HTMLInputElement>('input[formControlName="email"]');
  const password = el.querySelector<HTMLInputElement>('app-password-input input');
  if (!email || !password) throw new Error('credentials fields not rendered');
  email.value = 'ana@example.test';
  email.dispatchEvent(new Event('input'));
  password.value = 'secret-pass';
  password.dispatchEvent(new Event('input'));
}

async function settle(fixture: ComponentFixture<LoginPage>): Promise<void> {
  await fixture.whenStable();
  fixture.detectChanges();
}

function clickSubmit(el: HTMLElement, scope = 'form'): void {
  el.querySelector<HTMLButtonElement>(`${scope} button[type="submit"]`)?.click();
}

describe('LoginPage with an identity provider request', () => {
  afterEach(() => TestBed.resetTestingModule());

  it('logs in, starts the session on the API, then navigates to the authorize endpoint with the same request', async () => {
    const { fixture, el, http, assign, auth } = setup({ request: REQUEST });
    fillCredentials(el);
    clickSubmit(el);
    await settle(fixture);

    expect(auth.login).toHaveBeenCalledOnce();
    const session = http.expectOne(SESSION_URL);
    expect(session.request.method).toBe('POST');
    expect(session.request.withCredentials).toBe(true);
    expect(session.request.headers.get('Authorization')).toBe('Bearer login-token');
    expect(assign).not.toHaveBeenCalled();

    session.flush(null, { status: 204, statusText: 'No Content' });
    expect(assign).toHaveBeenCalledExactlyOnceWith(AUTHORIZE_URL);
    http.verify();
  });

  it('skips the credentials form when the user is already signed in', async () => {
    const { fixture, el, http, assign, auth } = setup({ request: REQUEST, signedIn: true });
    await settle(fixture);

    expect(el.querySelector('input[formControlName="email"]')).toBeNull();
    expect(auth.login).not.toHaveBeenCalled();
    http.expectOne(SESSION_URL).flush(null, { status: 204, statusText: 'No Content' });
    expect(assign).toHaveBeenCalledExactlyOnceWith(AUTHORIZE_URL);
  });

  it('continues after the second step of the password login', async () => {
    const { fixture, el, http, assign, auth } = setup({ request: REQUEST, challenge: true });
    fillCredentials(el);
    clickSubmit(el);
    await settle(fixture);

    expect(el.querySelector('[data-testid="two-factor-step"]')).not.toBeNull();
    http.expectNone(SESSION_URL);

    const code = el.querySelector<HTMLInputElement>('[data-testid="two-factor-code"]');
    if (!code) throw new Error('code field not rendered');
    code.value = '123456';
    code.dispatchEvent(new Event('input'));
    clickSubmit(el, '[data-testid="two-factor-step"]');
    await settle(fixture);

    expect(auth.completeTwoFactor).toHaveBeenCalledOnce();
    const session = http.expectOne(SESSION_URL);
    expect(session.request.headers.get('Authorization')).toBe('Bearer login-token');
    session.flush(null, { status: 204, statusText: 'No Content' });
    expect(assign).toHaveBeenCalledExactlyOnceWith(AUTHORIZE_URL);
  });

  it('waits for the pending legal documents before starting the session', async () => {
    const { fixture, el, http, assign, pending } = setup({
      request: REQUEST,
      signedIn: true,
      pending: true,
    });
    await settle(fixture);

    expect(el.querySelector('[data-testid="oidc-status"]')?.textContent).toContain(
      'Acepta los documentos pendientes',
    );
    http.expectNone(SESSION_URL);

    pending.set(false);
    fixture.detectChanges();
    await settle(fixture);
    http.expectOne(SESSION_URL).flush(null, { status: 204, statusText: 'No Content' });
    expect(assign).toHaveBeenCalledExactlyOnceWith(AUTHORIZE_URL);
  });

  it.each([
    [403, 'No se pudo iniciar la sesión'],
    [429, 'demasiados intentos'],
    [500, 'problema del servidor'],
  ])(
    'shows a Spanish message with a retry for status %i and retries the session',
    async (status, text) => {
      const { fixture, el, http, assign } = setup({ request: REQUEST, signedIn: true });
      await settle(fixture);

      http.expectOne(SESSION_URL).flush({ error: 'refused' }, { status, statusText: 'Error' });
      fixture.detectChanges();

      const alert = el.querySelector('[data-testid="oidc-error"]');
      expect(alert?.textContent).toContain(text);
      expect(alert?.querySelector('[role="alert"]')).not.toBeNull();
      const retry = el.querySelector<HTMLElement>('[data-testid="oidc-retry"]');
      expect(retry).not.toBeNull();

      retry?.click();
      fixture.detectChanges();
      http.expectOne(SESSION_URL).flush(null, { status: 204, statusText: 'No Content' });
      expect(assign).toHaveBeenCalledExactlyOnceWith(AUTHORIZE_URL);
    },
  );

  it('ends the stored session and asks for the credentials again when the token is refused', async () => {
    const { fixture, el, http, assign, auth } = setup({ request: REQUEST, signedIn: true });
    await settle(fixture);

    http
      .expectOne(SESSION_URL)
      .flush({ error: 'invalid_token' }, { status: 401, statusText: 'Unauthorized' });
    fixture.detectChanges();

    expect(auth.logout).toHaveBeenCalledOnce();
    expect(assign).not.toHaveBeenCalled();
    expect(el.querySelector('input[formControlName="email"]')).not.toBeNull();
    expect(el.textContent).toContain('Tu sesión ha caducado');
  });
});

describe('LoginPage with an invalid request', () => {
  afterEach(() => TestBed.resetTestingModule());

  it('ignores a malformed request and keeps the normal sign-in', async () => {
    const { fixture, el, http, router, assign, auth } = setup({ request: 'not a valid value' });
    fillCredentials(el);
    clickSubmit(el);
    await settle(fixture);

    expect(auth.login).toHaveBeenCalledOnce();
    http.expectNone(SESSION_URL);
    // The regular post-login destination (a full-page move to the workspace), not the provider flow.
    expect(assign).toHaveBeenCalledExactlyOnceWith('/workspace/');
    expect(assign).not.toHaveBeenCalledWith(expect.stringContaining('/oidc/authorize'));
    expect(router.navigateByUrl).not.toHaveBeenCalled();
  });

  it('shows the form when a stored session is absent, even with a valid request', () => {
    const { el, http } = setup({ request: REQUEST });
    expect(el.querySelector('input[formControlName="email"]')).not.toBeNull();
    http.expectNone(SESSION_URL);
  });
});
