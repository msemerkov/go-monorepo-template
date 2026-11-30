import { QueryClientProvider } from '@tanstack/react-query';
import { render, screen, waitFor } from '@testing-library/react';
import { createMemoryRouter, RouterProvider } from 'react-router';
import { describe, expect, it } from 'vitest';

import { routes } from './router';
import { createTestQueryClient, jsonResponse, stubFetch } from './test/utils';

function renderAt(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  render(
    <QueryClientProvider client={createTestQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return router;
}

describe('routes', () => {
  it('renders the status page at / inside the app layout', async () => {
    stubFetch().mockResolvedValue(jsonResponse({ healthy: true, services: [] }));
    const router = renderAt('/');

    expect(await screen.findByRole('heading', { name: 'Состояние системы' })).toBeInTheDocument();
    expect(screen.getByText('Acme')).toBeInTheDocument();
    expect(screen.getByRole('main')).toContainElement(
      screen.getByRole('heading', { name: 'Состояние системы' }),
    );
    expect(router.state.location.pathname).toBe('/');
  });

  it.each(['/unknown', '/api/system/status', '/a/b/c?x=1'])('redirects %s to /', async (path) => {
    stubFetch().mockResolvedValue(jsonResponse({ healthy: true, services: [] }));
    const router = renderAt(path);

    await waitFor(() => expect(router.state.location.pathname).toBe('/'));
    expect(await screen.findByRole('heading', { name: 'Состояние системы' })).toBeInTheDocument();
  });
});
