import { CanActivateFn } from '@angular/router';
import { guestGuard } from '@corelog/core';

import { parseOidcRequest } from './oidc-request';

/**
 * Guest guard of the sign-in page. A valid `request` lets a signed-in user through, so the page can
 * continue the provider flow without the credentials form; everything else is the plain guest guard.
 */
export const oidcLoginGuestGuard: CanActivateFn = (route, state) => {
  if (parseOidcRequest(route.queryParamMap.get('request')) !== null) {
    return true;
  }
  return guestGuard(route, state);
};
