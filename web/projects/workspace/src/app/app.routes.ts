import { Routes } from '@angular/router';

import {
  authGuard,
  externalPath,
  requireOrgGuard,
  sameUrl,
  unsavedChangesGuard,
} from '@corelog/core';
import { CALENDAR_ROUTES } from '@corelog/features/calendar';
import { DASHBOARDS_ROUTES, DASHBOARD_ROUTES } from '@corelog/features/dashboard';
import { FILTERS_ROUTES } from '@corelog/features/filters';
import { NOTES_ROUTES } from '@corelog/features/notes';
import { PEOPLE_ROUTES } from '@corelog/features/people';
import { PROFILE_ROUTES } from '@corelog/features/profile';
import { PROJECT_PLANNING_ROUTES } from '@corelog/features/project-planning';
import { ROADMAP_ROUTES } from '@corelog/features/roadmap';
import { createProjectsRoutes } from '@corelog/features/projects';
import { TEAMS_ROUTES } from '@corelog/features/teams';
import { ISSUE_BROWSE_ROUTES, ISSUES_ROUTES, TIMESHEET_ROUTES } from '@corelog/features/issues';

/**
 * Project list at /projects and the project workspace at /projects/:key. The calendar, reports and
 * the settings sections owned by other features are routed here, so the project feature does not
 * depend on them. The planning screens are appended to the project children; an unknown child opens the board.
 */
const [projectList, projectNew, projectDetail] = createProjectsRoutes({
  children: [
    {
      path: 'calendar',
      title: 'Calendario',
      loadComponent: () => import('@corelog/features/calendar').then((m) => m.ProjectCalendarPage),
    },
    {
      path: 'reports',
      loadChildren: () => import('@corelog/features/reports').then((m) => m.REPORTS_ROUTES),
    },
  ],
  settingsSections: [
    {
      path: 'workflow',
      title: 'Flujo de trabajo',
      canDeactivate: [unsavedChangesGuard],
      loadComponent: () => import('@corelog/features/workflow').then((m) => m.WorkflowEditorPage),
    },
    {
      path: 'notifications',
      title: 'Notificaciones del proyecto',
      loadComponent: () =>
        import('@corelog/features/notification-settings').then((m) => m.ProjectNotificationsPage),
    },
    {
      path: 'automation',
      loadChildren: () => import('@corelog/features/automation').then((m) => m.AUTOMATION_ROUTES),
    },
    {
      path: 'import',
      loadChildren: () => import('@corelog/features/import-export').then((m) => m.IMPORT_ROUTES),
    },
    {
      path: 'export',
      loadChildren: () => import('@corelog/features/import-export').then((m) => m.EXPORT_ROUTES),
    },
  ],
});

const PROJECT_ROUTES: Routes = [
  projectList,
  projectNew,
  {
    ...projectDetail,
    children: [
      ...(projectDetail.children ?? []),
      ...PROJECT_PLANNING_ROUTES,
      ...ROADMAP_ROUTES,
      { path: '**', redirectTo: 'board' },
    ],
  },
];

/**
 * Workspace routes at /workspace/. Paths that belong to the portal or the admin app are handed over
 * with a full-page navigation. Everything inside the shell needs a session and an active organization.
 */
export const routes: Routes = [
  externalPath('login', '/login'),
  externalPath('onboarding', sameUrl),
  externalPath('admin/**', sameUrl),
  {
    path: '',
    canActivate: [authGuard, requireOrgGuard],
    canActivateChild: [authGuard, requireOrgGuard],
    loadComponent: () => import('./shell/workspace-shell').then((m) => m.WorkspaceShell),
    children: [
      { path: '', pathMatch: 'full', redirectTo: 'issues' },
      { path: 'issues', children: ISSUES_ROUTES },
      { path: 'browse', children: ISSUE_BROWSE_ROUTES },
      { path: 'timesheet', children: TIMESHEET_ROUTES },
      { path: 'filters', children: FILTERS_ROUTES },
      { path: 'profile', children: PROFILE_ROUTES },
      { path: 'people', children: PEOPLE_ROUTES },
      { path: 'projects', children: PROJECT_ROUTES },
      { path: 'dashboard', children: DASHBOARD_ROUTES },
      { path: 'dashboards', children: DASHBOARDS_ROUTES },
      { path: 'me/dashboard', pathMatch: 'full', redirectTo: 'dashboard' },
      { path: 'teams', children: TEAMS_ROUTES },
      { path: 'notes', children: NOTES_ROUTES },
      { path: 'calendar', children: CALENDAR_ROUTES },
      {
        path: '**',
        title: 'Página no encontrada',
        loadComponent: () => import('@corelog/ui/not-found').then((m) => m.NotFound),
      },
    ],
  },
];
