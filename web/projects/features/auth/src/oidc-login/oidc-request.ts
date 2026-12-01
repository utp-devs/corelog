/** Longest accepted value of the `request` parameter. The identity service seals a short query, so this is generous. */
export const OIDC_REQUEST_MAX_LENGTH = 4096;

/** Shape the identity service produces: base64url payload, a dot, base64url tag (no padding). */
const OIDC_REQUEST_PATTERN = /^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$/;

/**
 * Returns the `request` value when it has the shape the identity service produces, otherwise null. A
 * malformed value is ignored: the login then behaves as it does without the parameter.
 */
export function parseOidcRequest(raw: string | null | undefined): string | null {
  if (typeof raw !== 'string' || raw.length === 0 || raw.length > OIDC_REQUEST_MAX_LENGTH) {
    return null;
  }
  return OIDC_REQUEST_PATTERN.test(raw) ? raw : null;
}

/**
 * Origin of the configured API. The API is served from the same origin as the portal (the relative
 * API prefix resolves against the current page); an absolute API URL keeps its own origin.
 */
export function apiOrigin(apiUrl: string, pageUrl: string): string {
  const origin = new URL(apiUrl, pageUrl);
  if (origin.protocol !== 'https:' && origin.protocol !== 'http:') {
    throw new Error('The API URL must use http or https');
  }
  return origin.origin;
}

/** The fixed authorization endpoint of the API origin, with the validated request. Nothing else is interpolated. */
export function authorizeUrl(origin: string, request: string): string {
  const url = new URL('/oidc/authorize', origin);
  url.searchParams.set('request', request);
  return url.toString();
}
