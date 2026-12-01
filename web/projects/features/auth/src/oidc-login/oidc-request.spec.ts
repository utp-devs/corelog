import { OIDC_REQUEST_MAX_LENGTH, apiOrigin, authorizeUrl, parseOidcRequest } from './oidc-request';

describe('parseOidcRequest', () => {
  it('accepts the shape the identity service seals: base64url payload, a dot, base64url tag', () => {
    const value = 'eyJwdXJwb3NlIjoib2lkYyJ9.c2lnbmF0dXJlXzEyMy1h';
    expect(parseOidcRequest(value)).toBe(value);
  });

  it('ignores a missing, empty or oversized value', () => {
    expect(parseOidcRequest(null)).toBeNull();
    expect(parseOidcRequest(undefined)).toBeNull();
    expect(parseOidcRequest('')).toBeNull();
    expect(parseOidcRequest(`a.${'b'.repeat(OIDC_REQUEST_MAX_LENGTH)}`)).toBeNull();
  });

  it.each([
    ['no dot', 'abcdef'],
    ['two dots', 'a.b.c'],
    ['padding', 'YWJj.ZGVm=='],
    ['space', 'abc. def'],
    ['url', 'https://evil.example/x.y'],
    ['javascript scheme', 'javascript:alert(1).x'],
    ['quote', 'abc."def'],
    ['empty payload', '.abc'],
    ['empty tag', 'abc.'],
    ['newline', 'abc.def\n'],
  ])('ignores a value with the wrong shape (%s)', (_label, value) => {
    expect(parseOidcRequest(value)).toBeNull();
  });
});

describe('apiOrigin', () => {
  it('resolves a relative API prefix against the page origin', () => {
    expect(apiOrigin('/api/v1', 'https://corelog.example/login?request=x')).toBe(
      'https://corelog.example',
    );
  });

  it('keeps the origin of an absolute API URL', () => {
    expect(apiOrigin('https://api.corelog.example/api/v1', 'https://portal.example/')).toBe(
      'https://api.corelog.example',
    );
  });

  it('refuses a non http(s) API URL', () => {
    expect(() => apiOrigin('javascript:alert(1)', 'https://portal.example/')).toThrow();
  });
});

describe('authorizeUrl', () => {
  it('builds the fixed authorize path with the request as its only parameter', () => {
    const url = new URL(authorizeUrl('https://corelog.example', 'abc.def'));
    expect(url.origin).toBe('https://corelog.example');
    expect(url.pathname).toBe('/oidc/authorize');
    expect([...url.searchParams.keys()]).toEqual(['request']);
    expect(url.searchParams.get('request')).toBe('abc.def');
  });
});
