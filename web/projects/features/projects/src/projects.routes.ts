import { Route, Routes } from '@angular/router';
import { PROJECT_ROUTE_PARAM, projectRouteResolver, unsavedChangesGuard } from '@corelog/core';

import { createProjectSettingsRoute } from './project-settings/project-settings.routes';

/** Routes that other features contribute to the project workspace, supplied by the application. */
export interface ProjectWorkspaceExtensions {
  /** Children mounted under /projects/:key, after the default redirect (calendar, reports). */
  readonly children: Routes;
  /** Sections of the project settings shell, after the sections owned by this feature. */
  readonly settingsSections: Routes;
}

/**
 * Project list and project workspace, mounted by the application at /projects. The workspace route
 * takes the project key (or UUID) and resolves it into the current project; the default child opens
 * the board. The application appends the planning sections to the workspace children.
 */
export function createProjectsRoutes(extensions: ProjectWorkspaceExtensions): Routes {
  const workspace: Route = {
    path: `:${PROJECT_ROUTE_PARAM}`,
    resolve: { project: projectRouteResolver },
    loadComponent: () =>
      import('./project-workspace/project-workspace').then((m) => m.ProjectWorkspace),
    children: [
      {
        path: '',
        pathMatch: 'full',
        redirectTo: 'board',
      },
      ...extensions.children,
      createProjectSettingsRoute(extensions.settingsSections),
    ],
  };
  return [
    {
      path: '',
      title: 'Proyectos',
      loadComponent: () => import('./projects-page/projects-page').then((m) => m.ProjectsPage),
    },
    {
      path: 'new',
      title: 'Nuevo proyecto',
      canDeactivate: [unsavedChangesGuard],
      loadComponent: () => import('./project-wizard/project-wizard').then((m) => m.ProjectWizard),
    },
    workspace,
  ];
}
