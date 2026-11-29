import { DOCUMENT, Injectable, computed, inject, signal } from '@angular/core';

import { LOCATION_ASSIGN, LOGIN_URL } from '../config/navigation';
import { StorageService } from './storage.service';

/** Storage key of the session token. Kept stable so a session survives a reload and is shared by all tabs. */
export const AUTH_TOKEN_KEY = 'corelog.auth.token';

/** Storage key of the access token expiry (epoch milliseconds). Only written for short-lived tokens. */
export const AUTH_EXPIRES_AT_KEY = 'corelog.auth.expires_at';

/** Owns the bearer token. The token lives in localStorage, shared by every CoreLog app on the origin. */
@Injectable({ providedIn: 'root' })
export class SessionService {
  private readonly document = inject(DOCUMENT);
  private readonly storage = inject(StorageService);
  private readonly navigate = inject(LOCATION_ASSIGN);
  private readonly loginUrl = inject(LOGIN_URL);

  private readonly tokenState = signal<string | null>(this.storage.getItem(AUTH_TOKEN_KEY));

  readonly isAuthenticated = computed(() => this.tokenState() !== null);

  constructor() {
    // Another tab may sign in or out while this app is open.
    this.document.defaultView?.addEventListener('storage', (event: StorageEvent) => {
      if (event.key === AUTH_TOKEN_KEY || event.key === null) {
        this.tokenState.set(this.storage.getItem(AUTH_TOKEN_KEY));
      }
    });
  }

  token(): string | null {
    return this.tokenState();
  }

  /** Epoch milliseconds when the access token expires, or null when the server did not say. */
  expiresAt(): number | null {
    const raw = this.storage.getItem(AUTH_EXPIRES_AT_KEY);
    if (raw === null) {
      return null;
    }
    const value = Number(raw);
    return Number.isFinite(value) ? value : null;
  }

  startSession(token: string, expiresInSeconds?: number): void {
    this.storage.setItem(AUTH_TOKEN_KEY, token);
    if (expiresInSeconds !== undefined && expiresInSeconds > 0) {
      this.storage.setItem(AUTH_EXPIRES_AT_KEY, String(Date.now() + expiresInSeconds * 1000));
    } else {
      this.storage.removeItem(AUTH_EXPIRES_AT_KEY);
    }
    this.tokenState.set(token);
  }

  clear(): void {
    this.storage.removeItem(AUTH_TOKEN_KEY);
    this.storage.removeItem(AUTH_EXPIRES_AT_KEY);
    this.tokenState.set(null);
  }

  /** Ends the session and sends the user to the login page, returning to the current page. */
  expire(): void {
    this.clear();
    this.redirectToLogin();
  }

  /** Ends the session because it was closed from another device and tells the login page why. */
  endRevoked(): void {
    this.clear();
    this.navigate(`${this.loginUrl}?reason=session_revoked`);
  }

  redirectToLogin(): void {
    const location = this.document.defaultView?.location;
    const returnUrl = location ? `${location.pathname}${location.search}` : '/';
    this.navigate(`${this.loginUrl}?returnUrl=${encodeURIComponent(returnUrl)}`);
  }
}
