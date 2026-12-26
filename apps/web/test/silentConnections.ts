import { delay, http } from 'msw';
import { createElement } from 'react';
import { useConnections } from '@/api/queries.ts';
import { server } from './msw/handlers.ts';

function Reader() {
  useConnections();
  return null;
}

/** Reads the connections as the menu does, from a server that never answers for them. */
export function silentConnections() {
  server.use(http.get('/api/connections', () => delay('infinite')));
  return createElement(Reader);
}
