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

/** The access token is renewed this many seconds before it expires. */
export const TOKEN_RENEW_MARGIN_SECONDS = 60;

/** Lower bound of the proactive delay, so a very short token cannot cause a renewal loop. */
const MIN_RENEW_DELAY_MS = 5_000;

/** Whether a failed request was rejected because its access token expired. */
export function isTokenExpiredError(error: unknown): boolean {
  const apiError = asApiError(error);
  return apiError.status === 401 && apiError.code === TOKEN_EXPIRED_CODE;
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

  private inFlight: Promise<string> | null = null;
  private timer: ReturnType<typeof setTimeout> | null = null;
  private readonly renewedSubject = new Subject<string>();

  /** Emits the new access token after every successful renewal. */
  readonly renewed: Observable<string> = this.renewedSubject.asObservable();

  /**
   * Exchanges the refresh cookie for a new access token and stores it. Rejects with the API error when the
   * refresh is refused (401 auth.refresh_invalid when the cookie is missing, expired or reused).
   */
  refresh(): Promise<string> {
    this.inFlight ??= this.exchange().finally(() => {
      this.inFlight = null;
    });
    return this.inFlight;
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
    const armedFor = this.session.token();
    const delay = Math.max(
      MIN_RENEW_DELAY_MS,
      expiresInSeconds * 1000 - TOKEN_RENEW_MARGIN_SECONDS * 1000,
    );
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
      if (asApiError(error).status === 401) {
        this.session.expire();
      }
    }
  }
}
