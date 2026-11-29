import { Code, ConnectError, createClient, createRouterTransport } from "@connectrpc/connect";
import { describe, expect, it, vi } from "vitest";
import { IdentityService } from "../gen/momentum/identity/v1/identity_service_pb";
import { RhythmService } from "../gen/momentum/rhythm/v1/rhythm_service_pb";
import { refreshInterceptor } from "./transport";

const expired = () => new ConnectError("expired", Code.Unauthenticated);

describe("refreshInterceptor", () => {
  it("refreshes once and retries a call that was Unauthenticated", async () => {
    let fresh = false;
    const refresh = vi.fn(async () => {
      fresh = true;
      return true;
    });
    const transport = createRouterTransport(
      (r) =>
        r.service(RhythmService, {
          listRhythms: () => {
            if (!fresh) throw expired();
            return { rhythms: [{ name: "Running" }] };
          },
        }),
      { transport: { interceptors: [refreshInterceptor(refresh)] } },
    );
    const res = await createClient(RhythmService, transport).listRhythms({});
    expect(res.rhythms[0]?.name).toBe("Running");
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it("gives up after one failed refresh", async () => {
    const refresh = vi.fn(async () => false);
    const listRhythms = vi.fn(() => {
      throw expired();
    });
    const transport = createRouterTransport((r) => r.service(RhythmService, { listRhythms }), {
      transport: { interceptors: [refreshInterceptor(refresh)] },
    });
    await expect(createClient(RhythmService, transport).listRhythms({})).rejects.toMatchObject({
      code: Code.Unauthenticated,
    });
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(listRhythms).toHaveBeenCalledTimes(1);
  });

  it("never refreshes for RefreshSession itself", async () => {
    const refresh = vi.fn(async () => true);
    const transport = createRouterTransport(
      (r) =>
        r.service(IdentityService, {
          refreshSession: () => {
            throw expired();
          },
        }),
      { transport: { interceptors: [refreshInterceptor(refresh)] } },
    );
    await expect(createClient(IdentityService, transport).refreshSession({})).rejects.toBeInstanceOf(ConnectError);
    expect(refresh).not.toHaveBeenCalled();
  });

  it("shares one refresh between calls that fail together", async () => {
    let fresh = false;
    const refresh = vi.fn(async () => {
      await new Promise((r) => setTimeout(r, 5));
      fresh = true;
      return true;
    });
    const transport = createRouterTransport(
      (r) =>
        r.service(RhythmService, {
          listRhythms: () => {
            if (!fresh) throw expired();
            return {};
          },
        }),
      { transport: { interceptors: [refreshInterceptor(refresh)] } },
    );
    const client = createClient(RhythmService, transport);
    await Promise.all([client.listRhythms({}), client.listRhythms({}), client.listRhythms({})]);
    expect(refresh).toHaveBeenCalledTimes(1);
  });
});
