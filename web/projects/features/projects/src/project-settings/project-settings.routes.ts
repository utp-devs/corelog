import { Route, Routes } from '@angular/router';
import { unsavedChangesGuard } from '@corelog/core';

/** Sections of the settings shell that belong to the projects feature. */
const OWN_SECTIONS: Routes = [
  { path: '', pathMatch: 'full', redirectTo: 'details' },
  {
    path: 'details',
    title: 'Detalles del proyecto',
    canDeactivate: [unsavedChangesGuard],
    loadComponent: () => import('./details/project-details-page').then((m) => m.ProjectDetailsPage),
  },
  {
    path: 'access',
    title: 'Acceso al proyecto',
    loadComponent: () => import('./access/project-access-page').then((m) => m.ProjectAccessPage),
  },
  {
    path: 'roles',
    title: 'Roles del proyecto',
    loadComponent: () => import('./roles/project-roles-page').then((m) => m.ProjectRolesPage),
  },
  {
    path: 'permissions',
    title: 'Permisos del proyecto',
    canDeactivate: [unsavedChangesGuard],
    loadComponent: () =>
      import('./permissions/project-permissions-matrix-page').then(
        (m) => m.ProjectPermissionsMatrixPage,
      ),
  },
  {
    path: 'issue-types',
    title: 'Tipos de incidencia',
    loadComponent: () =>
      import('./issue-types/project-issue-types-page').then((m) => m.ProjectIssueTypesPage),
  },
  {
    path: 'versions',
    title: 'Versiones',
    loadComponent: () =>
      import('./versions/project-versions-page').then((m) => m.ProjectVersionsPage),
  },
  {
    path: 'components',
    title: 'Componentes',
    loadComponent: () =>
      import('./components/project-components-page').then((m) => m.ProjectComponentsPage),
  },
  {
    path: 'fields',
    title: 'Campos',
    loadComponent: () => import('./fields/project-fields-page').then((m) => m.ProjectFieldsPage),
  },
];

const DANGER_SECTION: Route = {
  path: 'danger',
  title: 'Zona de peligro',
  loadComponent: () => import('./danger/project-danger-page').then((m) => m.ProjectDangerPage),
};

/**
 * The project settings shell (`/projects/:key/settings/...`). Sections that belong to other
 * features (workflow, notifications, automation, import and export) are passed in by the
 * application, which keeps this feature free of imports from other features.
 */
export function createProjectSettingsRoute(extraSections: Routes): Route {
  return {
    path: 'settings',
    title: 'Configuración',
    loadComponent: () => import('./project-settings-shell').then((m) => m.ProjectSettingsShell),
    children: [...OWN_SECTIONS, ...extraSections, DANGER_SECTION],
  };
}
