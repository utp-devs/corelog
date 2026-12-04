import { Injectable, inject } from '@angular/core';
import { provideHttpClient, withInterceptors, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { vi } from 'vitest';

import { provideCorelogTesting } from '../../testing';
import { TokenRefreshService } from '../services/token-refresh.service';
import { authInterceptor } from '../interceptors/auth.interceptor';
import { errorInterceptor } from '../interceptors/error.interceptor';
import { AUTH_EXPIRES_AT_KEY, AUTH_TOKEN_KEY, SessionService } from '../services/session.service';
import { AuthStore } from './auth.store';
import { resetOnLogout } from './session-scoped';

const USER_RESPONSE = {
  id: 'u-1',
  name: 'Ada',
  email: 'ada@example.com',
  role: 'admin',
  created_at: '2026-01-01T00:00:00Z',
};

const LOGIN_RESPONSE = { data: { token: 'sample-jwt-token', user: USER_RESPONSE } };

/** Store that counts how often it was reset because the session ended. */
@Injectable({ providedIn: 'root' })
class SessionScopedProbe {
  resets = 0;

  constructor() {
    resetOnLogout(() => {
      this.resets += 1;
    });
  }
}

function setup(): HttpTestingController {
  TestBed.configureTestingModule({
    providers: [
      provideCorelogTesting(),
      provideHttpClient(withXhr(), withInterceptors([authInterceptor, errorInterceptor])),
      provideHttpClientTesting(),
    ],
  });
  return TestBed.inject(HttpTestingController);
}

async function signIn(http: HttpTestingController): Promise<AuthStore> {
  const store = TestBed.inject(AuthStore);
  const pending = store.login({ email: 'ada@example.com', password: 'clave-prueba' });
  http.expectOne('/api/v1/auth/login').flush(LOGIN_RESPONSE);
  await pending;
  return store;
}

describe('AuthStore', () => {
  beforeEach(() => localStorage.clear());

  it('initializes with default state', () => {
    setup();
    const store = TestBed.inject(AuthStore);
    expect(store.user()).toBeNull();
    expect(store.status()).toBe('idle');
    expect(store.error()).toBeNull();
    expect(store.sessionChecked()).toBe(false);
  });

  it('clears session and token on logout', async () => {
    const http = setup();
    const store = await signIn(http);
    expect(store.user()?.name).toBe('Ada');

    store.logout();
    http.expectOne('/api/v1/auth/logout').flush(null);

    expect(store.user()).toBeNull();
    expect(store.status()).toBe('idle');
    expect(store.sessionChecked()).toBe(true);
    expect(localStorage.getItem(AUTH_TOKEN_KEY)).toBeNull();
    http.verify();
  });

  it('resets the stores that depend on the session when it ends', async () => {
    const http = setup();
    const probe = TestBed.inject(SessionScopedProbe);
    TestBed.flushEffects();
    const store = await signIn(http);
    TestBed.flushEffects();
    const resetsWhileSignedIn = probe.resets;

    store.logout();
    http.expectOne('/api/v1/auth/logout').flush(null);
    TestBed.flushEffects();

    expect(probe.resets).toBeGreaterThan(resetsWhileSignedIn);
  });

  it('sends the server logout with the token that was active', async () => {
    const http = setup();
    const store = await signIn(http);

    store.logout();

    const request = http.expectOne('/api/v1/auth/logout');
    expect(request.request.method).toBe('POST');
    expect(request.request.headers.get('Authorization')).toBe('Bearer sample-jwt-token');
    request.flush(null);
  });

  it('stores the token and the account after a login', async () => {
    const http = setup();
    const store = await signIn(http);

    expect(localStorage.getItem(AUTH_TOKEN_KEY)).toBe('sample-jwt-token');
    expect(store.status()).toBe('authenticated');
    expect(store.sessionChecked()).toBe(true);
    expect(store.isAuthenticated()).toBe(true);
    expect(store.isPlatformAdmin()).toBe(true);
    expect(store.displayName()).toBe('Ada');
    http.verify();
  });

  it('keeps the API message and rethrows when the login is rejected', async () => {
    const http = setup();
    const store = TestBed.inject(AuthStore);

    const pending = store.login({ email: 'ada@example.com', password: 'mala' });
    http
      .expectOne('/api/v1/auth/login')
      .flush(
        { error: { message: 'Correo o contraseña no válidos', code: 'auth.invalid_credentials' } },
        { status: 401, statusText: 'Unauthorized' },
      );

    await expect(pending).rejects.toMatchObject({ status: 401, code: 'auth.invalid_credentials' });
    expect(store.status()).toBe('error');
    expect(store.error()).toBe('Correo o contraseña no válidos');
    expect(store.sessionChecked()).toBe(true);
    expect(localStorage.getItem(AUTH_TOKEN_KEY)).toBeNull();
    http.verify();
  });

  it('registers the account and then signs in with the same credentials', async () => {
    const http = setup();
    const store = TestBed.inject(AuthStore);

    const pending = store.register({
      firstName: 'Ada',
      lastName: 'Lovelace',
      phone: { country: 'PE', number: '912345678' },
      email: 'ada@example.com',
      password: 'clave-prueba',
      passwordConfirmation: 'clave-prueba',
      consents: [{ slug: 'privacy_policy', version: 1 }],
    });
    http.expectOne('/api/v1/auth/register').flush({ data: USER_RESPONSE });
    const login = http.expectOne('/api/v1/auth/login');
    expect(login.request.body).toEqual({ email: 'ada@example.com', password: 'clave-prueba' });
    login.flush(LOGIN_RESPONSE);
    await pending;

    expect(store.user()?.email).toBe('ada@example.com');
    expect(store.status()).toBe('authenticated');
    expect(localStorage.getItem(AUTH_TOKEN_KEY)).toBe('sample-jwt-token');
    http.verify();
  });

  it('restores the account from the stored token', async () => {
    const http = setup();
    TestBed.inject(SessionService).startSession('stored-token');
    const store = TestBed.inject(AuthStore);

    const pending = store.restoreSession();
    const request = http.expectOne('/api/v1/users/me');
    expect(request.request.headers.get('Authorization')).toBe('Bearer stored-token');
    request.flush({ data: USER_RESPONSE });
    await pending;

    expect(store.user()?.id).toBe('u-1');
    expect(store.status()).toBe('authenticated');
    expect(store.sessionChecked()).toBe(true);
    expect(localStorage.getItem(AUTH_TOKEN_KEY)).toBe('stored-token');
    http.verify();
  });

  it('discards an invalid stored token without redirecting', async () => {
    const http = setup();
    const session = TestBed.inject(SessionService);
    session.startSession('expired-token');
    const store = TestBed.inject(AuthStore);

    const pending = store.restoreSession();
    http
      .expectOne('/api/v1/users/me')
      .flush(
        { error: { message: 'Sesión expirada' } },
        { status: 401, statusText: 'Unauthorized' },
      );
    await pending;

    expect(localStorage.getItem(AUTH_TOKEN_KEY)).toBeNull();
    expect(session.isAuthenticated()).toBe(false);
    expect(store.user()).toBeNull();
    expect(store.status()).toBe('idle');
    expect(store.sessionChecked()).toBe(true);
    http.verify();
  });

  it('marks the session as checked without a request when no token is stored', async () => {
    const http = setup();
    const store = TestBed.inject(AuthStore);

    await store.restoreSession();

    expect(store.status()).toBe('idle');
    expect(store.sessionChecked()).toBe(true);
    http.expectNone('/api/v1/users/me');
  });

  it('replaces the account after a profile update and keeps it on failure', async () => {
    const http = setup();
    const store = await signIn(http);

    const pending = store.updateProfile({ displayName: 'Ada L.' });
    const request = http.expectOne({ method: 'PATCH', url: '/api/v1/users/me' });
    expect(request.request.body).toEqual({ display_name: 'Ada L.' });
    request.flush({ data: { ...USER_RESPONSE, display_name: 'Ada L.' } });
    await pending;

    expect(store.displayName()).toBe('Ada L.');

    const failing = store.updateProfile({ jobTitle: 'x' });
    http
      .expectOne({ method: 'PATCH', url: '/api/v1/users/me' })
      .flush(
        { error: { message: 'Demasiado largo' } },
        { status: 422, statusText: 'Unprocessable' },
      );
    await expect(failing).rejects.toMatchObject({ status: 422 });
    expect(store.displayName()).toBe('Ada L.');
    http.verify();
  });

  it('sends the password change and rejects when the server refuses it', async () => {
    const http = setup();
    const store = await signIn(http);

    const pending = store.changePassword({
      currentPassword: 'clave-prueba',
      newPassword: 'nueva-clave',
    });
    const request = http.expectOne('/api/v1/users/me/password');
    expect(request.request.body).toEqual({
      current_password: 'clave-prueba',
      new_password: 'nueva-clave',
      new_password_confirmation: 'nueva-clave',
    });
    request.flush(null);
    await pending;

    const failing = store.changePassword({ currentPassword: 'mala', newPassword: 'nueva-clave' });
    http
      .expectOne('/api/v1/users/me/password')
      .flush(
        { error: { message: 'Contraseña actual incorrecta' } },
        { status: 400, statusText: 'Bad Request' },
      );
    await expect(failing).rejects.toMatchObject({ status: 400 });
    http.verify();
  });

  it('derives the display name from the name when no display name is set', async () => {
    const http = setup();
    const store = await signIn(http);
    expect(store.displayName()).toBe('Ada');
    expect(store.isPlatformAdmin()).toBe(true);
    store.logout();
    http.expectOne('/api/v1/auth/logout').flush(null);
    expect(store.displayName()).toBeNull();
    expect(store.isPlatformAdmin()).toBe(false);
  });

  it('replaces the signed-in account in place when the profile changes', async () => {
    const http = setup();
    const store = await signIn(http);

    const current = store.user();
    if (!current) throw new Error('expected a signed-in user');
    store.setUser({ ...current, name: 'Ada Lovelace', avatarKey: 'k-2' });

    expect(store.displayName()).toBe('Ada Lovelace');
    expect(store.user()?.avatarKey).toBe('k-2');
    expect(store.isAuthenticated()).toBe(true);
    http.verify();
  });

  it('keeps the expiry of a short-lived token from the sign-in answer', async () => {
    const http = setup();
    const store = TestBed.inject(AuthStore);
    const pending = store.login({ email: 'ada@example.com', password: 'clave-prueba' });
    http
      .expectOne('/api/v1/auth/login')
      .flush({ data: { ...LOGIN_RESPONSE.data, expires_in: 300 } });
    await pending;
    expect(localStorage.getItem(AUTH_EXPIRES_AT_KEY)).not.toBeNull();
    expect(TestBed.inject(SessionService).expiresAt()).toBeGreaterThan(Date.now());
  });

  it('stores no expiry for a sign-in answer without expires_in', async () => {
    const http = setup();
    await signIn(http);
    expect(localStorage.getItem(AUTH_EXPIRES_AT_KEY)).toBeNull();
    http.verify();
  });

  it('renews a token that is about to expire before checking the account', async () => {
    const http = setup();
    localStorage.setItem(AUTH_TOKEN_KEY, 'token-viejo');
    localStorage.setItem(AUTH_EXPIRES_AT_KEY, String(Date.now() + 10_000));
    const store = TestBed.inject(AuthStore);
    const pending = store.restoreSession();
    http
      .expectOne('/api/v1/auth/refresh')
      .flush({ data: { token: 'token-nuevo', expires_in: 300, user: USER_RESPONSE } });
    await new Promise<void>((resolve) => setTimeout(resolve, 0));
    const me = http.expectOne('/api/v1/users/me');
    expect(me.request.headers.get('Authorization')).toBe('Bearer token-nuevo');
    me.flush({ data: USER_RESPONSE });
    await pending;
    expect(store.isAuthenticated()).toBe(true);
  });

  it('checks a long-lived stored token without renewing it', async () => {
    const http = setup();
    localStorage.setItem(AUTH_TOKEN_KEY, 'token-largo');
    const store = TestBed.inject(AuthStore);
    const pending = store.restoreSession();
    http.expectOne('/api/v1/users/me').flush({ data: USER_RESPONSE });
    await pending;
    http.expectNone('/api/v1/auth/refresh');
    expect(store.isAuthenticated()).toBe(true);
  });

  it('keeps a stored session when its near-expiry renewal fails for another reason', async () => {
    const http = setup();
    localStorage.setItem(AUTH_TOKEN_KEY, 'token-viejo');
    localStorage.setItem(AUTH_EXPIRES_AT_KEY, String(Date.now() + 10_000));
    const store = TestBed.inject(AuthStore);
    const pending = store.restoreSession();
    http
      .expectOne('/api/v1/auth/refresh')
      .flush({ error: { message: 'x', code: 'internal' } }, { status: 503, statusText: 'x' });
    await pending;
    expect(localStorage.getItem(AUTH_TOKEN_KEY)).toBe('token-viejo');
    expect(store.isAuthenticated()).toBe(false);
    expect(store.sessionChecked()).toBe(true);
  });
});

describe('AuthStore proactive renewal after a page load', () => {
  beforeEach(() => {
    localStorage.clear();
    vi.useFakeTimers();
  });

  afterEach(() => {
    TestBed.inject(TokenRefreshService).cancel();
    vi.useRealTimers();
  });

  it('schedules the renewal from the stored expiry when a far-expiry session is restored', async () => {
    const http = setup();
    localStorage.setItem(AUTH_TOKEN_KEY, 'token-1');
    localStorage.setItem(AUTH_EXPIRES_AT_KEY, String(Date.now() + 300_000));
    const store = TestBed.inject(AuthStore);

    const pending = store.restoreSession();
    http.expectOne('/api/v1/users/me').flush({ data: USER_RESPONSE });
    await pending;

    await vi.advanceTimersByTimeAsync(239_000);
    http.expectNone('/api/v1/auth/refresh');
    await vi.advanceTimersByTimeAsync(1_000);
    http
      .expectOne('/api/v1/auth/refresh')
      .flush({ data: { token: 'token-2', expires_in: 300, user: USER_RESPONSE } });
    await vi.advanceTimersByTimeAsync(0);
    expect(localStorage.getItem(AUTH_TOKEN_KEY)).toBe('token-2');
    http.verify();
  });

  it('renews once at once when the restored token is inside the renewal margin', async () => {
    const http = setup();
    localStorage.setItem(AUTH_TOKEN_KEY, 'token-viejo');
    localStorage.setItem(AUTH_EXPIRES_AT_KEY, String(Date.now() + 10_000));
    const store = TestBed.inject(AuthStore);

    const pending = store.restoreSession();
    http
      .expectOne('/api/v1/auth/refresh')
      .flush({ data: { token: 'token-nuevo', expires_in: 300, user: USER_RESPONSE } });
    await vi.advanceTimersByTimeAsync(0);
    http.expectOne('/api/v1/users/me').flush({ data: USER_RESPONSE });
    await pending;

    // The renewed token is armed for its own expiry, so nothing else is requested right away.
    await vi.advanceTimersByTimeAsync(60_000);
    http.expectNone('/api/v1/auth/refresh');
    http.verify();
  });

  it('renews once at once when the stored token has already expired', async () => {
    const http = setup();
    localStorage.setItem(AUTH_TOKEN_KEY, 'token-viejo');
    localStorage.setItem(AUTH_EXPIRES_AT_KEY, String(Date.now() - 5_000));
    const store = TestBed.inject(AuthStore);

    const pending = store.restoreSession();
    http
      .expectOne('/api/v1/auth/refresh')
      .flush({ data: { token: 'token-nuevo', expires_in: 300, user: USER_RESPONSE } });
    await vi.advanceTimersByTimeAsync(0);
    http.expectOne('/api/v1/users/me').flush({ data: USER_RESPONSE });
    await pending;

    expect(localStorage.getItem(AUTH_TOKEN_KEY)).toBe('token-nuevo');
    http.verify();
  });

  it('arms nothing when the stored token has no expiry', async () => {
    const http = setup();
    localStorage.setItem(AUTH_TOKEN_KEY, 'token-largo');
    const store = TestBed.inject(AuthStore);

    const pending = store.restoreSession();
    http.expectOne('/api/v1/users/me').flush({ data: USER_RESPONSE });
    await pending;

    await vi.advanceTimersByTimeAsync(10 * 60_000);
    http.expectNone('/api/v1/auth/refresh');
    http.verify();
  });

  it('clears the renewal timer on logout', async () => {
    const http = setup();
    localStorage.setItem(AUTH_TOKEN_KEY, 'token-1');
    localStorage.setItem(AUTH_EXPIRES_AT_KEY, String(Date.now() + 300_000));
    const store = TestBed.inject(AuthStore);

    const pending = store.restoreSession();
    http.expectOne('/api/v1/users/me').flush({ data: USER_RESPONSE });
    await pending;

    store.logout();
    http.expectOne('/api/v1/auth/logout').flush(null);
    await vi.advanceTimersByTimeAsync(10 * 60_000);
    http.expectNone('/api/v1/auth/refresh');
    http.verify();
  });

  it('does not double-renew when two apps restore the same session in one tab', async () => {
    const http = setup();
    localStorage.setItem(AUTH_TOKEN_KEY, 'token-viejo');
    localStorage.setItem(AUTH_EXPIRES_AT_KEY, String(Date.now() + 10_000));
    const first = TestBed.inject(AuthStore);
    const second = TestBed.runInInjectionContext(() => new AuthStore());

    const restoring = Promise.all([first.restoreSession(), second.restoreSession()]);
    const renewals = http.match('/api/v1/auth/refresh');
    expect(renewals.length).toBe(1);
    renewals[0].flush({ data: { token: 'token-nuevo', expires_in: 300, user: USER_RESPONSE } });
    await vi.advanceTimersByTimeAsync(0);
    const accounts = http.match('/api/v1/users/me');
    expect(accounts.length).toBe(2);
    accounts.forEach((request) => request.flush({ data: USER_RESPONSE }));
    await restoring;

    expect(first.isAuthenticated()).toBe(true);
    expect(second.isAuthenticated()).toBe(true);
    http.verify();
  });
});
