import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createRouterTransport, type ConnectRouter } from "@connectrpc/connect";
import { render } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { App } from "../App";
import { UserSchema, type User } from "../gen/momentum/identity/v1/user_pb";

export const priya: User = create(UserSchema, {
  id: "8d0a3c55-2f3f-4c1e-9f5c-7a3c3c1b9b10",
  email: "priya@example.com",
  name: "Priya",
  timezone: "America/Chicago",
});

export const unauthenticated = () => new ConnectError("no session", Code.Unauthenticated);

/**
 * renderApp renders the whole app at path on a mocked Connect transport.
 * routes registers the services the test needs; an unregistered RPC fails
 * with Unimplemented, as a server without that service would.
 */
export function renderApp(path: string, routes: (router: ConnectRouter) => void, opts: { devAuth?: boolean } = {}) {
  window.history.replaceState(null, "", path);
  const transport = createRouterTransport(routes);
  const user = userEvent.setup();
  const utils = render(<App transport={transport} devAuth={opts.devAuth ?? true} />);
  return { user, ...utils };
}
