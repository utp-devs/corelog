import { HttpErrorResponse, provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { API_URL } from '@corelog/core';

import { OidcLoginService, failureStatus, oidcSessionFailureMessage } from './oidc-login.service';

describe('OidcLoginService', () => {
  let service: OidcLoginService;
  let http: HttpTestingController;
  const origin = window.location.origin;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(withXhr()),
        provideHttpClientTesting(),
        { provide: API_URL, useValue: '/api/v1' },
      ],
    });
    service = TestBed.inject(OidcLoginService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('posts to the session endpoint of the API origin with the bearer token and credentials', () => {
    let completed = false;
    service.establishSession('tok-123').subscribe(() => (completed = true));

    const req = http.expectOne(`${origin}/oidc/session`);
    expect(req.request.method).toBe('POST');
    expect(req.request.withCredentials).toBe(true);
    expect(req.request.headers.get('Authorization')).toBe('Bearer tok-123');
    req.flush(null, { status: 204, statusText: 'No Content' });
    expect(completed).toBe(true);
  });

  it('propagates the HTTP status of a refused session', () => {
    let status = 0;
    service
      .establishSession('tok')
      .subscribe({ error: (error: unknown) => (status = failureStatus(error)) });

    http
      .expectOne(`${origin}/oidc/session`)
      .flush({ error: 'forbidden' }, { status: 403, statusText: 'Forbidden' });
    expect(status).toBe(403);
  });

  it('builds the authorize URL of the same origin', () => {
    expect(service.authorizeUrl('abc.def')).toBe(`${origin}/oidc/authorize?request=abc.def`);
  });
});

describe('oidcSessionFailureMessage', () => {
  it.each([
    [403, /No se pudo iniciar la sesión/],
    [429, /demasiados intentos/],
    [0, /No hay conexión/],
    [500, /problema del servidor/],
    [503, /problema del servidor/],
  ])('describes status %i in Spanish', (status, pattern) => {
    expect(oidcSessionFailureMessage(status)).toMatch(pattern);
  });
});

describe('failureStatus', () => {
  it('returns 0 for errors that are not HTTP answers', () => {
    expect(failureStatus(new Error('boom'))).toBe(0);
    expect(failureStatus(new HttpErrorResponse({ status: 429 }))).toBe(429);
  });

  it('reads the status of an ApiError, as the error interceptor passes it on', () => {
    const apiError = { status: 403, code: 'auth.forbidden', message: 'x', details: [] };
    expect(failureStatus(apiError)).toBe(403);
  });
});
