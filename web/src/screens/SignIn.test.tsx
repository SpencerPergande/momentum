import { screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { DevAuthService, type DevSignInRequest } from "../gen/momentum/dev/v1/dev_auth_service_pb";
import { IdentityService } from "../gen/momentum/identity/v1/identity_service_pb";
import { RhythmService } from "../gen/momentum/rhythm/v1/rhythm_service_pb";
import { priya, renderApp, unauthenticated } from "../test/render";

describe("landing and sign-in", () => {
  it("shows the pitch and a Google button that is not on yet", async () => {
    renderApp("/", (r) => {
      r.service(IdentityService, {
        getCurrentUser: () => {
          throw unauthenticated();
        },
        refreshSession: () => {
          throw unauthenticated();
        },
      });
    });
    expect(await screen.findByRole("heading", { name: "Some things are good for us but hard to start." })).toBeVisible();
    expect(
      screen.getByText("Momentum keeps us moving in the right direction. Build your first rhythm and start taking steps today."),
    ).toBeVisible();
    const google = screen.getByRole("button", { name: "Continue with Google" });
    expect(google).toBeDisabled();
    expect(google).toHaveAccessibleDescription(/Coming soon/);
    expect(screen.getByText("New here or coming back, this one button does both.")).toBeVisible();
    expect(screen.getByRole("link", { name: "Terms" })).toBeVisible();
    expect(screen.getByRole("link", { name: "Privacy Policy" })).toBeVisible();
  });

  it("hides Dev sign-in when the build is not dev and the server has no DevAuthService", async () => {
    renderApp(
      "/",
      (r) => {
        r.service(IdentityService, {
          getCurrentUser: () => {
            throw unauthenticated();
          },
        });
      },
      { devAuth: false },
    );
    await screen.findByRole("button", { name: "Continue with Google" });
    // Give the probe time to answer Unimplemented.
    await new Promise((res) => setTimeout(res, 20));
    expect(screen.queryByRole("button", { name: "Dev sign-in" })).not.toBeInTheDocument();
  });

  it("signs a new test user in and opens Pick your first rhythm", async () => {
    const calls: DevSignInRequest[] = [];
    let signedIn = false;
    const { user } = renderApp("/", (r) => {
      r.service(IdentityService, {
        getCurrentUser: () => {
          if (!signedIn) throw unauthenticated();
          return { user: priya };
        },
      });
      r.service(DevAuthService, {
        devSignIn: (req) => {
          calls.push(req);
          signedIn = true;
          return { user: priya, isNewUser: true };
        },
      });
    });

    await user.type(await screen.findByLabelText("Test user"), "priya");
    await user.click(screen.getByRole("button", { name: "Dev sign-in" }));

    expect(await screen.findByRole("heading", { name: "What is hard to start?" })).toBeVisible();
    expect(window.location.pathname).toBe("/first");
    expect(calls).toHaveLength(1);
    expect(calls[0]!.testUser).toBe("priya");
    expect(calls[0]!.timezone).not.toBe("");
    expect(calls[0]!.requestId).toMatch(/^[0-9a-f-]{36}$/);
  });

  it("sends a returning user to the map", async () => {
    let signedIn = false;
    const { user } = renderApp("/", (r) => {
      r.service(IdentityService, {
        getCurrentUser: () => {
          if (!signedIn) throw unauthenticated();
          return { user: priya };
        },
      });
      r.service(DevAuthService, {
        devSignIn: () => {
          signedIn = true;
          return { user: priya, isNewUser: false };
        },
      });
      r.service(RhythmService, {
        listRhythms: () => ({ rhythms: [{ id: "r1", name: "Running", icon: "running" }] }),
      });
    });
    await user.type(await screen.findByLabelText("Test user"), "priya");
    await user.click(screen.getByRole("button", { name: "Dev sign-in" }));
    expect(await screen.findByRole("heading", { name: "Running" })).toBeVisible();
    expect(screen.getByRole("listitem", { name: /Today, no step yet/ })).toBeInTheDocument();
  });

  it("refuses a test user name the server would reject, without calling it", async () => {
    const devSignIn = vi.fn();
    const { user } = renderApp("/", (r) => {
      r.service(IdentityService, {
        getCurrentUser: () => {
          throw unauthenticated();
        },
      });
      r.service(DevAuthService, { devSignIn });
    });
    await user.type(await screen.findByLabelText("Test user"), "Priya Smith!");
    await user.click(screen.getByRole("button", { name: "Dev sign-in" }));
    expect(await screen.findByText(/lowercase letters, digits and dashes/)).toBeVisible();
    expect(screen.getByLabelText("Test user")).toHaveAttribute("aria-invalid", "true");
    expect(devSignIn).not.toHaveBeenCalled();
  });

  it("keeps the invite code through sign-in", async () => {
    const calls: DevSignInRequest[] = [];
    const { user } = renderApp("/i/k7Qm2xPa", (r) => {
      r.service(IdentityService, {
        getCurrentUser: () => {
          throw unauthenticated();
        },
      });
      r.service(RhythmService, {
        resolveInvite: () => ({
          preview: { status: 1, starterName: "Jo", rhythm: { name: "Miles to New Year", unit: "miles", members: [] } },
        }),
      });
      r.service(DevAuthService, {
        devSignIn: (req) => {
          calls.push(req);
          return { user: priya, isNewUser: true, inviteCode: req.inviteCode };
        },
      });
    });
    expect(await screen.findByRole("heading", { name: "Sign in to join" })).toBeVisible();
    await user.type(screen.getByLabelText("Test user"), "sam");
    await user.click(screen.getByRole("button", { name: "Dev sign-in" }));
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0]!.inviteCode).toBe("k7Qm2xPa");
    expect(window.location.pathname).toBe("/i/k7Qm2xPa");
  });
});
