import { HttpInterceptorFn, HttpRequest } from '@angular/common/http';
import { inject } from '@angular/core';
import { catchError, from, switchMap, throwError } from 'rxjs';

import { API_URL } from '../config/api.config';
import { SKIP_AUTH } from '../config/http-context';
import { SessionService } from '../services/session.service';
import {
  TokenRefreshService,
  isRenewalRefused,
  isTokenExpiredError,
  markRenewalUnavailable,
} from '../services/token-refresh.service';

/** Auth endpoints never trigger a renewal: a refresh that fails must not start another one. */
const REFRESH_EXEMPT_PATHS = ['/auth/login', '/auth/refresh', '/auth/logout'];

function isRefreshExempt(url: string, baseUrl: string): boolean {
  const path = url.slice(baseUrl.length).split('?')[0];
  return REFRESH_EXEMPT_PATHS.includes(path);
}

function withBearer(request: HttpRequest<unknown>, token: string): HttpRequest<unknown> {
  return request.clone({ setHeaders: { Authorization: `Bearer ${token}` } });
}

/**
 * Adds `Authorization: Bearer <token>` to API requests. Public requests are left untouched.
 *
 * When a request fails because its access token expired, the token is renewed once (concurrent
 * requests share the renewal) and the request is retried once with the new token. If the renewal is
 * refused (401 auth.refresh_invalid), the original 401 is passed on and the error interceptor ends the session
 * as it does for any rejected token. Any other renewal failure keeps the session. Tokens without an expiry never
 * reach that path.
 */
export const authInterceptor: HttpInterceptorFn = (request, next) => {
  const baseUrl = inject(API_URL);
  if (request.context.get(SKIP_AUTH) || !request.url.startsWith(baseUrl)) {
    return next(request);
  }
  const session = inject(SessionService);
  const refresher = inject(TokenRefreshService);
  const sentToken = session.token();
  if (!sentToken) {
    return next(request);
  }
  const authenticated = withBearer(request, sentToken);
  if (isRefreshExempt(request.url, baseUrl)) {
    return next(authenticated);
  }

  return next(authenticated).pipe(
    catchError((error: unknown) => {
      if (!isTokenExpiredError(error)) {
        return throwError(() => error);
      }
      return from(renewedToken(session, refresher, sentToken, error)).pipe(
        switchMap((token) => next(withBearer(request, token))),
      );
    }),
  );
};

/**
 * The token to retry with: the current one when another request already renewed it, otherwise a fresh
 * renewal. A refused renewal rejects with the original error.
 */
function renewedToken(
  session: SessionService,
  refresher: TokenRefreshService,
  sentToken: string,
  originalError: unknown,
): Promise<string> {
  const current = session.token();
  if (current === null) {
    return Promise.reject(originalError);
  }
  if (current !== sentToken) {
    return Promise.resolve(current);
  }
  return refresher.refresh().catch((refreshError: unknown) => {
    // A refusal ends the session through the error interceptor. Any other failure keeps it: the original
    // error is marked so that the request fails without ending the session, and the next request renews again.
    if (!isRenewalRefused(refreshError)) {
      markRenewalUnavailable(originalError);
    }
    return Promise.reject(originalError);
  });
}
