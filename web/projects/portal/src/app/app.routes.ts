import { CanActivateFn, Routes } from '@angular/router';

import { authGuard, guestGuard } from '@corelog/core';
import { AUTH_ROUTES, oidcLoginGuestGuard } from '@corelog/features/auth';
import { ONBOARDING_ROUTES } from '@corelog/features/organizations';
import { landingGuard } from './routing/landing.guard';

/**
 * Pages that only signed-out users may open. The invitation preview is public. The sign-in page lets a
 * signed-in user through when the identity provider sent the browser with a valid request.
 */
const GUEST_ONLY_GUARDS = new Map<string, CanActivateFn>([
  ['login', oidcLoginGuestGuard],
  ['register', guestGuard],
]);

/**
 * Portal routes at the origin root: sign-in, registration, invitation preview (public) and the
 * onboarding wizard (signed in, outside the app shell). Everything else is a not-found page.
 */
export const routes: Routes = [
  { path: '', pathMatch: 'full', canActivate: [landingGuard], children: [] },
  ...AUTH_ROUTES.map((route) => {
    const guard = GUEST_ONLY_GUARDS.get(route.path ?? '');
    return guard ? { ...route, canActivate: [guard] } : route;
  }),
  {
    path: 'onboarding',
    canActivate: [authGuard],
    canActivateChild: [authGuard],
    children: ONBOARDING_ROUTES,
  },
  {
    path: '**',
    title: 'Página no encontrada',
    loadComponent: () => import('./portal-not-found').then((m) => m.PortalNotFound),
  },
];
