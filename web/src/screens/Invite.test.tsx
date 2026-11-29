import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { IdentityService } from "../gen/momentum/identity/v1/identity_service_pb";
import { InviteRhythmSchema, InviteStatus } from "../gen/momentum/rhythm/v1/invite_pb";
import { RhythmService } from "../gen/momentum/rhythm/v1/rhythm_service_pb";
import { KeepRule } from "../gen/momentum/rhythm/v1/tempo_pb";
import { renderApp, unauthenticated } from "../test/render";
import { ruleSentence } from "./Invite";

const loggedOut = {
  getCurrentUser: () => {
    throw unauthenticated();
  },
};

describe("invite links", () => {
  it("shows a logged-out visitor the invite before sign-in", async () => {
    renderApp("/i/k7Qm2xPa", (r) => {
      r.service(IdentityService, loggedOut);
      r.service(RhythmService, {
        resolveInvite: (req) => {
          expect(req.code).toBe("k7Qm2xPa");
          return {
            preview: {
              status: InviteStatus.ACTIVE,
              starterName: "Jo",
              rhythm: {
                name: "Miles to New Year",
                icon: "running",
                unit: "miles",
                smallStepText: "One mile",
                lightAmount: 0.5,
                steadyAmount: 1,
                strongAmount: 3,
                keepRule: KeepRule.STEADY_OR_MORE,
                endsOn: { year: 2027, month: 1, day: 1 },
                daysLeft: 40,
                members: [{ name: "Jo", isStarter: true }, { name: "Sam" }, { name: "Priya" }, { name: "Marcus" }],
              },
            },
          };
        },
      });
    });
    expect(await screen.findByRole("heading", { name: /Miles to New Year/ })).toBeVisible();
    expect(screen.getByText("Jo sent an invite to a rhythm")).toBeVisible();
    expect(screen.getByText("Jo, Sam, and 2 others are in · 40 days left")).toBeVisible();
    expect(screen.getByRole("heading", { name: "Sign in to join" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Continue with Google" })).toBeDisabled();
  });

  it("says when an invite is turned off", async () => {
    renderApp("/i/k7Qm2xPa", (r) => {
      r.service(IdentityService, loggedOut);
      r.service(RhythmService, {
        resolveInvite: () => ({ preview: { status: InviteStatus.TURNED_OFF, starterName: "Jo" } }),
      });
    });
    expect(
      await screen.findByRole("heading", { name: "This invite is turned off. Ask Jo for a new link." }),
    ).toBeVisible();
  });

  it("says when a code leads nowhere", async () => {
    renderApp("/i/unknown-code", (r) => {
      r.service(IdentityService, loggedOut);
      r.service(RhythmService, {
        resolveInvite: () => {
          throw new ConnectError("no invite", Code.NotFound);
        },
      });
    });
    expect(await screen.findByRole("heading", { name: "This invite link does not lead anywhere." })).toBeVisible();
  });

  it("writes the rule in one sentence", () => {
    const r = create(InviteRhythmSchema, {
      unit: "miles",
      steadyAmount: 1,
      keepRule: KeepRule.ANY_STEP,
      smallStepText: "One mile",
    });
    expect(ruleSentence(r)).toBe("Any step every day. Small step: One mile.");
  });
});
