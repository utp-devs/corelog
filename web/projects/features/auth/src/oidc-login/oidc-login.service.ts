import { DOCUMENT } from '@angular/common';
import { HttpClient, HttpErrorResponse, HttpHeaders } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { API_URL, isApiError, publicRequest } from '@corelog/core';
import { Observable, map } from 'rxjs';

import { apiOrigin, authorizeUrl } from './oidc-request';

/** Spanish message for a failed POST /oidc/session. 401 is handled by the page (the session is ended there). */
export function oidcSessionFailureMessage(status: number): string {
  if (status === 403) {
    return 'No se pudo iniciar la sesión en la aplicación que lo solicitó. Inténtalo de nuevo o contacta con tu administrador.';
  }
  if (status === 429) {
    return 'Hay demasiados intentos seguidos. Espera un momento y vuelve a intentarlo.';
  }
  if (status === 0) {
    return 'No hay conexión con el servidor. Comprueba tu conexión e inténtalo de nuevo.';
  }
  return 'No pudimos completar el inicio de sesión por un problema del servidor. Inténtalo de nuevo.';
}

/**
 * HTTP status of a failed request, or 0 when it never got an answer. The error interceptor normalizes
 * HTTP failures into an ApiError before they reach the caller, so both shapes are read.
 */
export function failureStatus(error: unknown): number {
  if (error instanceof HttpErrorResponse) return error.status;
  if (isApiError(error)) return error.status;
  return 0;
}

/**
 * Second step of the identity provider flow: stores the SSO cookie of the API origin for the signed-in
 * session, and builds the authorization URL the browser is sent to afterwards.
 */
@Injectable({ providedIn: 'root' })
export class OidcLoginService {
  private readonly http = inject(HttpClient);
  private readonly apiUrl = inject(API_URL);
  private readonly document = inject(DOCUMENT);

  /** Sets the `corelog_sso` cookie. The access token travels in the header; the cookie is sent with credentials. */
  establishSession(accessToken: string): Observable<void> {
    return this.http
      .post<unknown>(`${this.origin()}/oidc/session`, null, {
        context: publicRequest(),
        withCredentials: true,
        headers: new HttpHeaders({ Authorization: `Bearer ${accessToken}` }),
      })
      .pipe(map(() => undefined));
  }

  /** Full-page URL that resumes the provider flow with the validated request. */
  authorizeUrl(request: string): string {
    return authorizeUrl(this.origin(), request);
  }

  private origin(): string {
    const page = this.document.defaultView?.location.href ?? 'http://localhost/';
    return apiOrigin(this.apiUrl, page);
  }
}
