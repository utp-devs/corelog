import { HttpClient } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { Observable, Subject, firstValueFrom } from 'rxjs';

import { API_URL } from '../config/api.config';
import { publicRequest } from '../config/http-context';
import type { AuthResponseDto } from './api/auth-api.service';
import { SessionService } from './session.service';
import { asApiError } from '../utils/api-error';

/** Error code of a 401 caused by an expired access token. A refresh can fix it. */
export const TOKEN_EXPIRED_CODE = 'auth.token_expired';

/** Error code of a 401 on the refresh endpoint: the refresh cookie is missing, expired or reused. Only this ends the session. */
export const REFRESH_REFUSED_CODE = 'auth.refresh_invalid';

/** The access token is renewed this many seconds before it expires. */
export const TOKEN_RENEW_MARGIN_SECONDS = 60;

/** Lower bound of the proactive delay, so a very short token cannot cause a renewal loop. */
const MIN_RENEW_DELAY_MS = 5_000;
/** Wait after the first failed renewal; it doubles with each further failure. */
const RENEW_BACKOFF_BASE_MS = 1_000;
/** The wait between renewal attempts never grows beyond this. */
const RENEW_BACKOFF_MAX_MS = 30_000;

/** Whether a failed request was rejected because its access token expired. */
export function isTokenExpiredError(error: unknown): boolean {
  const apiError = asApiError(error);
  return apiError.status === 401 && apiError.code === TOKEN_EXPIRED_CODE;
}

/** Whether the server refused the renewal itself. Only then the session is over. */
export function isRenewalRefused(error: unknown): boolean {
  const apiError = asApiError(error);
  return apiError.status === 401 && apiError.code === REFRESH_REFUSED_CODE;
}

/**
 * The renewal in progress. Kept at module level so every service instance in the tab shares one request,
 * even when two CoreLog apps start in the same page: the server rotates the refresh token on every use.
 */
let sharedInFlight: Promise<string> | null = null;

/** Errors of requests whose renewal failed for another reason (network, 5xx, timeout): the session is kept. */
const unavailableRenewals = new WeakSet<object>();

/** Marks the error of a request that could not be retried because the renewal was unavailable. */
export function markRenewalUnavailable(error: unknown): void {
  if (typeof error === 'object' && error !== null) {
    unavailableRenewals.add(error);
  }
}

/** Whether the error was marked by markRenewalUnavailable. The error interceptor keeps the session for it. */
export function isRenewalUnavailable(error: unknown): boolean {
  return typeof error === 'object' && error !== null && unavailableRenewals.has(error);
}

function renewBackoffMs(failures: number): number {
  return Math.min(RENEW_BACKOFF_MAX_MS, RENEW_BACKOFF_BASE_MS * 2 ** (failures - 1));
}

/**
 * Renews the short-lived access token with the refresh cookie (POST /auth/refresh). Concurrent callers
 * share one request, because the server rotates the refresh token on every use. A proactive timer renews
 * the token shortly before `expires_in` elapses; it is bound to the token it was armed for, so a session
 * that ended or was replaced in the meantime is left alone.
 */
@Injectable({ providedIn: 'root' })
export class TokenRefreshService {
  private readonly http = inject(HttpClient);
  private readonly baseUrl = inject(API_URL);
  private readonly session = inject(SessionService);

  private timer: ReturnType<typeof setTimeout> | null = null;
  /** Consecutive renewals that failed without a refusal, and the earliest time of the next attempt. */
  private failures = 0;
  private retryAt = 0;
  private lastFailure: unknown = null;
  private readonly renewedSubject = new Subject<string>();

  /** Emits the new access token after every successful renewal. */
  readonly renewed: Observable<string> = this.renewedSubject.asObservable();

  /**
   * Exchanges the refresh cookie for a new access token and stores it. Rejects with the API error when the
   * refresh is refused (401 auth.refresh_invalid when the cookie is missing, expired or reused).
   */
  refresh(): Promise<string> {
    sharedInFlight ??= this.attempt().finally(() => {
      sharedInFlight = null;
    });
    return sharedInFlight;
  }

  /**
   * One renewal, bounded by backoff: after a failure other than a refusal, attempts inside the backoff window
   * fail at once with the same error, without a request. A refusal ends the backoff and the session.
   */
  private async attempt(): Promise<string> {
    if (this.failures > 0 && Date.now() < this.retryAt) {
      throw this.lastFailure;
    }
    try {
      const token = await this.exchange();
      this.failures = 0;
      return token;
    } catch (error) {
      if (isRenewalRefused(error)) {
        this.failures = 0;
        throw error;
      }
      this.failures += 1;
      this.lastFailure = error;
      this.retryAt = Date.now() + renewBackoffMs(this.failures);
      throw error;
    }
  }

  /**
   * Arms the proactive renewal for the token just stored. Tokens without `expires_in` arm nothing, so
   * long-lived tokens keep their behaviour.
   */
  schedule(expiresInSeconds: number | undefined): void {
    this.cancel();
    if (expiresInSeconds === undefined || expiresInSeconds <= 0) {
      return;
    }
    const delay = Math.max(
      MIN_RENEW_DELAY_MS,
      expiresInSeconds * 1000 - TOKEN_RENEW_MARGIN_SECONDS * 1000,
    );
    this.arm(this.session.token(), delay);
  }

  /**
   * Re-arms the proactive renewal for a token restored from storage, from its stored expiry (epoch ms), as
   * after a login. Inside the renewal margin, or already expired, the token is renewed at once. Null means
   * the server did not report an expiry, so nothing is armed.
   */
  resume(expiresAtMs: number | null): void {
    if (expiresAtMs === null) {
      return;
    }
    const remainingSeconds = (expiresAtMs - Date.now()) / 1000;
    if (remainingSeconds > TOKEN_RENEW_MARGIN_SECONDS) {
      this.schedule(remainingSeconds);
      return;
    }
    void this.renewProactively(this.session.token());
  }

  private arm(armedFor: string | null, delay: number): void {
    this.timer = setTimeout(() => {
      this.timer = null;
      void this.renewProactively(armedFor);
    }, delay);
  }

  /** Disarms the proactive renewal. */
  cancel(): void {
    if (this.timer !== null) {
      clearTimeout(this.timer);
      this.timer = null;
    }
  }

  private async exchange(): Promise<string> {
    const response = await firstValueFrom(
      this.http.post<{ data: AuthResponseDto }>(`${this.baseUrl}/auth/refresh`, null, {
        context: publicRequest(),
        withCredentials: true,
      }),
    );
    const { token, expires_in: expiresIn } = response.data;
    this.session.startSession(token, expiresIn);
    this.schedule(expiresIn);
    this.renewedSubject.next(token);
    return token;
  }

  private async renewProactively(armedFor: string | null): Promise<void> {
    if (armedFor === null || this.session.token() !== armedFor) {
      return;
    }
    try {
      await this.refresh();
    } catch (error) {
      if (isRenewalRefused(error)) {
        this.session.expire();
        return;
      }
      // Renewal unavailable: keep the session and try again after the backoff.
      if (this.session.token() === armedFor) {
        this.arm(armedFor, renewBackoffMs(this.failures));
      }
    }
  }
}
