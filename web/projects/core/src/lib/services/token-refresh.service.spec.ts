import { provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { vi } from 'vitest';

import { LocationRecorder, provideCorelogTesting, recordLocation } from '../../testing';
import { TokenRefreshService, isTokenExpiredError } from './token-refresh.service';
import { SessionService } from './session.service';

function setup(recorder: LocationRecorder = recordLocation()) {
  TestBed.configureTestingModule({
    providers: [
      provideCorelogTesting(recorder),
      provideHttpClient(withXhr()),
      provideHttpClientTesting(),
    ],
  });
  return {
    refresher: TestBed.inject(TokenRefreshService),
    session: TestBed.inject(SessionService),
    backend: TestBed.inject(HttpTestingController),
    recorder,
  };
}

describe('TokenRefreshService', () => {
  beforeEach(() => {
    localStorage.clear();
    vi.useFakeTimers();
  });

  afterEach(() => {
    TestBed.inject(TokenRefreshService).cancel();
    vi.useRealTimers();
  });

  it('shares one request between concurrent callers and stores the new token', async () => {
    const { refresher, session, backend } = setup();
    session.startSession('token-1', 300);
    const first = refresher.refresh();
    const second = refresher.refresh();
    const requests = backend.match('/api/v1/auth/refresh');
    expect(requests.length).toBe(1);
    expect(requests[0].request.withCredentials).toBe(true);
    requests[0].flush({ data: { token: 'token-2', expires_in: 300, user: {} } });
    await expect(first).resolves.toBe('token-2');
    await expect(second).resolves.toBe('token-2');
    expect(session.token()).toBe('token-2');
    expect(session.expiresAt()).not.toBeNull();
  });

  it('renews shortly before expires_in elapses, once per scheduled token', async () => {
    const { refresher, session, backend } = setup();
    session.startSession('token-1', 300);
    refresher.schedule(300);

    await vi.advanceTimersByTimeAsync(239_999);
    backend.expectNone('/api/v1/auth/refresh');
    await vi.advanceTimersByTimeAsync(1);
    const renewal = backend.expectOne('/api/v1/auth/refresh');
    renewal.flush({ data: { token: 'token-2', expires_in: 300, user: {} } });
    await vi.advanceTimersByTimeAsync(0);
    expect(session.token()).toBe('token-2');

    // The renewed token arms the next renewal.
    await vi.advanceTimersByTimeAsync(240_000);
    backend
      .expectOne('/api/v1/auth/refresh')
      .flush({ data: { token: 'token-3', expires_in: 300, user: {} } });
    await vi.advanceTimersByTimeAsync(0);
    expect(session.token()).toBe('token-3');
  });

  it('arms nothing for tokens without expires_in', async () => {
    const { refresher, session, backend } = setup();
    session.startSession('token-largo');
    refresher.schedule(undefined);
    await vi.advanceTimersByTimeAsync(10 * 60_000);
    backend.expectNone('/api/v1/auth/refresh');
  });

  it('does not renew a session that ended or was replaced before the timer fired', async () => {
    const { refresher, session, backend } = setup();
    session.startSession('token-1', 300);
    refresher.schedule(300);
    session.startSession('token-otro', 300);
    await vi.advanceTimersByTimeAsync(5 * 60_000);
    backend.expectNone('/api/v1/auth/refresh');
  });

  it('ends the session when the scheduled renewal is refused with 401', async () => {
    const { refresher, session, backend, recorder } = setup();
    session.startSession('token-1', 300);
    refresher.schedule(300);
    await vi.advanceTimersByTimeAsync(240_000);
    backend
      .expectOne('/api/v1/auth/refresh')
      .flush(
        { error: { message: 'x', code: 'auth.refresh_invalid' } },
        { status: 401, statusText: 'x' },
      );
    await vi.advanceTimersByTimeAsync(0);
    expect(session.isAuthenticated()).toBe(false);
    expect(recorder.urls[0]).toContain('/login?returnUrl=');
  });

  it('recognizes the expired-token error code only on 401', () => {
    expect(
      isTokenExpiredError({ status: 401, code: 'auth.token_expired', message: 'x', details: [] }),
    ).toBe(true);
    expect(
      isTokenExpiredError({ status: 403, code: 'auth.token_expired', message: 'x', details: [] }),
    ).toBe(false);
    expect(
      isTokenExpiredError({ status: 401, code: 'auth.unauthorized', message: 'x', details: [] }),
    ).toBe(false);
  });

  it('keeps the session after a server error and backs off before the next attempt', async () => {
    const { refresher, session, backend } = setup();
    session.startSession('token-1', 300);
    const first = refresher.refresh();
    backend
      .expectOne('/api/v1/auth/refresh')
      .flush({ error: { message: 'x', code: 'internal' } }, { status: 500, statusText: 'x' });
    await expect(first).rejects.toMatchObject({ status: 500 });
    expect(session.token()).toBe('token-1');

    await expect(refresher.refresh()).rejects.toMatchObject({ status: 500 });
    backend.expectNone('/api/v1/auth/refresh');

    await vi.advanceTimersByTimeAsync(1_000);
    const second = refresher.refresh();
    backend
      .expectOne('/api/v1/auth/refresh')
      .flush({ data: { token: 'token-2', expires_in: 300, user: {} } });
    await expect(second).resolves.toBe('token-2');
    expect(session.token()).toBe('token-2');
  });

  it('treats a network failure as unavailable, not as a refusal', async () => {
    const { refresher, session, backend } = setup();
    session.startSession('token-1', 300);
    const attempt = refresher.refresh();
    backend.expectOne('/api/v1/auth/refresh').error(new ProgressEvent('error'));
    await expect(attempt).rejects.toMatchObject({ status: 0 });
    expect(session.isAuthenticated()).toBe(true);
  });

  it('retries a failed scheduled renewal and keeps the session', async () => {
    const { refresher, session, backend } = setup();
    session.startSession('token-1', 300);
    refresher.schedule(300);
    await vi.advanceTimersByTimeAsync(240_000);
    backend
      .expectOne('/api/v1/auth/refresh')
      .flush({ error: { message: 'x', code: 'internal' } }, { status: 503, statusText: 'x' });
    await vi.advanceTimersByTimeAsync(0);
    expect(session.isAuthenticated()).toBe(true);

    await vi.advanceTimersByTimeAsync(1_000);
    backend
      .expectOne('/api/v1/auth/refresh')
      .flush({ data: { token: 'token-2', expires_in: 300, user: {} } });
    await vi.advanceTimersByTimeAsync(0);
    expect(session.token()).toBe('token-2');
  });
});
