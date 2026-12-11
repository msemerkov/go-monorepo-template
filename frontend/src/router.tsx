import { Navigate, type NonIndexRouteObject } from 'react-router';

import { AppLayout } from './layouts/AppLayout';
import { StatusPage } from './views/StatusPage';

export const routes: NonIndexRouteObject[] = [
  {
    element: <AppLayout />,
    errorElement: (
      <section className="status-page" role="alert">
        <h1>Произошла ошибка</h1>
        <p className="status-error">Не удалось отобразить страницу. Попробуйте обновить её.</p>
      </section>
    ),
    children: [
      { index: true, element: <StatusPage /> },
      { path: '*', element: <Navigate to="/" replace /> },
    ],
  },
];
