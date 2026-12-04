import { HttpClient, provideHttpClient, withInterceptors, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { LocationRecorder, provideCorelogTesting, recordLocation } from '../../testing';
import { AUTH_TOKEN_KEY, SessionService } from '../services/session.service';
import { authInterceptor } from './auth.interceptor';
import { errorInterceptor } from './error.interceptor';
import { loadingInterceptor } from './loading.interceptor';

const EXPIRED = { error: { message: 'Tu sesión ha expirado.', code: 'auth.token_expired' } };
const REFRESH_OK = { data: { token: 'token-2', expires_in: 300, user: {} } };

function setup(recorder: LocationRecorder = recordLocation()) {
  TestBed.configureTestingModule({
    providers: [
      provideCorelogTesting(recorder),
      provideHttpClient(
        withXhr(),
        withInterceptors([loadingInterceptor, errorInterceptor, authInterceptor]),
      ),
      provideHttpClientTesting(),
    ],
  });
  return {
    http: TestBed.inject(HttpClient),
    backend: TestBed.inject(HttpTestingController),
    session: TestBed.inject(SessionService),
    recorder,
  };
}

/** Lets every pending promise of the renewal chain run. */
const settle = () => new Promise<void>((resolve) => setTimeout(resolve, 0));

describe('auth refresh in the HTTP interceptor', () => {
  beforeEach(() => localStorage.clear());

  it('leaves a 401 untouched for tokens without expiry (no renewal request)', () => {
    const { http, backend, session } = setup();
    session.startSession('token-largo');
    let status: number | undefined;
    http.get('/api/v1/notes').subscribe({ error: (e: { status: number }) => (status = e.status) });
    backend
      .expectOne('/api/v1/notes')
      .flush(
        { error: { message: 'x', code: 'auth.unauthorized' } },
        { status: 401, statusText: 'x' },
      );
    backend.expectNone('/api/v1/auth/refresh');
    expect(status).toBe(401);
  });

  it('renews an expired token once and retries the request with the new token', async () => {
    const { http, backend, session } = setup();
    session.startSession('token-1', 300);
    let body: unknown;
    http.get('/api/v1/notes').subscribe((value) => (body = value));
    backend.expectOne('/api/v1/notes').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });

    const refresh = backend.expectOne('/api/v1/auth/refresh');
    expect(refresh.request.method).toBe('POST');
    expect(refresh.request.withCredentials).toBe(true);
    refresh.flush(REFRESH_OK);
    await settle();

    const retry = backend.expectOne('/api/v1/notes');
    expect(retry.request.headers.get('Authorization')).toBe('Bearer token-2');
    retry.flush({ ok: true });
    expect(body).toEqual({ ok: true });
    expect(session.token()).toBe('token-2');
    backend.verify();
  });

  it('shares one renewal between concurrent requests that expired together', async () => {
    const { http, backend, session } = setup();
    session.startSession('token-1', 300);
    http.get('/api/v1/a').subscribe();
    http.get('/api/v1/b').subscribe();
    backend.expectOne('/api/v1/a').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });
    backend.expectOne('/api/v1/b').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });

    const refreshes = backend.match('/api/v1/auth/refresh');
    expect(refreshes.length).toBe(1);
    refreshes[0].flush(REFRESH_OK);
    await settle();
    await settle();

    expect(backend.expectOne('/api/v1/a').request.headers.get('Authorization')).toBe(
      'Bearer token-2',
    );
    expect(backend.expectOne('/api/v1/b').request.headers.get('Authorization')).toBe(
      'Bearer token-2',
    );
    backend.verify();
  });

  it('retries once: a second expiry is passed on without another renewal', async () => {
    const { http, backend, session } = setup();
    session.startSession('token-1', 300);
    let received: { status?: number } | undefined;
    http.get('/api/v1/notes').subscribe({ error: (e: { status: number }) => (received = e) });
    backend.expectOne('/api/v1/notes').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });
    backend.expectOne('/api/v1/auth/refresh').flush(REFRESH_OK);
    await settle();
    backend.expectOne('/api/v1/notes').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });
    backend.expectNone('/api/v1/auth/refresh');
    expect(received?.status).toBe(401);
    expect(session.isAuthenticated()).toBe(false);
  });

  it('ends the session and keeps the return URL when the renewal is refused', async () => {
    const recorder = recordLocation();
    const { http, backend, session } = setup(recorder);
    session.startSession('token-1', 300);
    let received: { status?: number } | undefined;
    http.get('/api/v1/notes').subscribe({ error: (e: { status: number }) => (received = e) });
    backend.expectOne('/api/v1/notes').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });
    backend
      .expectOne('/api/v1/auth/refresh')
      .flush(
        { error: { message: 'x', code: 'auth.refresh_invalid' } },
        { status: 401, statusText: 'Unauthorized' },
      );
    await settle();
    await settle();

    expect(received?.status).toBe(401);
    expect(localStorage.getItem(AUTH_TOKEN_KEY)).toBeNull();
    expect(recorder.urls[0]).toContain('/login?returnUrl=');
  });

  it('never renews on the auth endpoints themselves', () => {
    const { http, backend, session } = setup();
    session.startSession('token-1', 300);
    http.post('/api/v1/auth/logout', null).subscribe({ error: () => undefined });
    backend
      .expectOne('/api/v1/auth/logout')
      .flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });
    backend.expectNone('/api/v1/auth/refresh');
  });

  it('retries with a token another request already renewed, without a second renewal', async () => {
    const { http, backend, session } = setup();
    session.startSession('token-1', 300);
    let body: unknown;
    http.get('/api/v1/a').subscribe((value) => (body = value));
    http.get('/api/v1/b').subscribe();
    backend.expectOne('/api/v1/b').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });
    backend.expectOne('/api/v1/auth/refresh').flush(REFRESH_OK);
    await settle();
    backend.expectOne('/api/v1/b').flush({ ok: true });
    backend.expectOne('/api/v1/a').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });
    await settle();
    backend.expectNone('/api/v1/auth/refresh');
    backend.expectOne('/api/v1/a').flush({ ok: 'a' });
    expect(body).toEqual({ ok: 'a' });
    backend.verify();
  });

  it('keeps the session when the renewal fails with a server error', async () => {
    const recorder = recordLocation();
    const { http, backend, session } = setup(recorder);
    session.startSession('token-1', 300);
    let received: { status?: number } | undefined;
    http.get('/api/v1/notes').subscribe({ error: (e: { status: number }) => (received = e) });
    backend.expectOne('/api/v1/notes').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });
    backend
      .expectOne('/api/v1/auth/refresh')
      .flush({ error: { message: 'x', code: 'internal' } }, { status: 500, statusText: 'x' });
    await settle();

    expect(received?.status).toBe(401);
    expect(session.token()).toBe('token-1');
    expect(localStorage.getItem(AUTH_TOKEN_KEY)).toBe('token-1');
    expect(recorder.urls).toEqual([]);
  });

  it('does not renew during the backoff and renews again once it has passed', async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    try {
      const { http, backend, session } = setup();
      session.startSession('token-1', 300);
      http.get('/api/v1/a').subscribe({ error: () => undefined });
      backend.expectOne('/api/v1/a').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });
      backend
        .expectOne('/api/v1/auth/refresh')
        .flush({ error: { message: 'x', code: 'internal' } }, { status: 500, statusText: 'x' });
      await settle();

      let during: { status?: number } | undefined;
      http.get('/api/v1/b').subscribe({ error: (e: { status: number }) => (during = e) });
      backend.expectOne('/api/v1/b').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });
      await settle();
      backend.expectNone('/api/v1/auth/refresh');
      expect(during?.status).toBe(401);
      expect(session.isAuthenticated()).toBe(true);

      vi.setSystemTime(Date.now() + 1_100);
      http.get('/api/v1/c').subscribe();
      backend.expectOne('/api/v1/c').flush(EXPIRED, { status: 401, statusText: 'Unauthorized' });
      backend
        .expectOne('/api/v1/auth/refresh')
        .flush({ data: { token: 'token-2', expires_in: 300, user: {} } });
      await settle();
      backend.expectOne('/api/v1/c').flush({ ok: true });
      expect(session.token()).toBe('token-2');
      backend.verify();
    } finally {
      vi.useRealTimers();
    }
  });
});
