import { Navigate, type RouteObject } from 'react-router';

import { AppLayout } from './layouts/AppLayout';
import { StatusPage } from './views/StatusPage';

export const routes: RouteObject[] = [
  {
    element: <AppLayout />,
    children: [
      { index: true, element: <StatusPage /> },
      { path: '*', element: <Navigate to="/" replace /> },
    ],
  },
];
