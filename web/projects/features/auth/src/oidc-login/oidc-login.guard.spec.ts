import { TestBed } from '@angular/core/testing';
import { ActivatedRouteSnapshot, RouterStateSnapshot, convertToParamMap } from '@angular/router';
import { HOME_URL, LOCATION_ASSIGN, SessionService } from '@corelog/core';
import { vi } from 'vitest';

import { oidcLoginGuestGuard } from './oidc-login.guard';

function route(query: Record<string, string>): ActivatedRouteSnapshot {
  return { queryParamMap: convertToParamMap(query) } as unknown as ActivatedRouteSnapshot;
}

const state = {} as RouterStateSnapshot;

describe('oidcLoginGuestGuard', () => {
  function run(query: Record<string, string>, signedIn: boolean) {
    const assign = vi.fn<(url: string) => void>();
    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [
        { provide: SessionService, useValue: { isAuthenticated: () => signedIn } },
        { provide: LOCATION_ASSIGN, useValue: assign },
        { provide: HOME_URL, useValue: '/workspace/' },
      ],
    });
    const result = TestBed.runInInjectionContext(() => oidcLoginGuestGuard(route(query), state));
    return { result, assign };
  }

  afterEach(() => TestBed.resetTestingModule());

  it('lets a signed-in user through when the provider request is valid', () => {
    const { result, assign } = run({ request: 'abc.def' }, true);
    expect(result).toBe(true);
    expect(assign).not.toHaveBeenCalled();
  });

  it('sends a signed-in user home when the request is missing or malformed', () => {
    const queries: Record<string, string>[] = [{}, { request: 'not valid' }];
    for (const query of queries) {
      const { result, assign } = run(query, true);
      expect(result).toBe(false);
      expect(assign).toHaveBeenCalledWith('/workspace/');
    }
  });

  it('lets a signed-out user through in every case', () => {
    expect(run({}, false).result).toBe(true);
    expect(run({ request: 'abc.def' }, false).result).toBe(true);
  });
});
