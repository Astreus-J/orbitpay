import { describe, expect, it, vi } from "vitest";
import { OrbitPayClient, OrbitPayError } from "./index.js";

function reply(body: unknown, status = 200, contentType = "application/json"): typeof fetch {
  return vi.fn(async () =>
    new Response(typeof body === "string" ? body : JSON.stringify(body), {
      status,
      headers: { "Content-Type": contentType },
    }),
  ) as unknown as typeof fetch;
}

describe("OrbitPayClient.getMeta", () => {
  it("returns the service description and normalises the base URL", async () => {
    const meta = { service: "orbitpay-api", version: "test", api_version: "v1", network: "testnet" };
    const f = reply(meta);
    const client = new OrbitPayClient({ baseUrl: "http://localhost:8080//", fetch: f });

    await expect(client.getMeta()).resolves.toEqual(meta);
    expect(vi.mocked(f).mock.calls[0]?.[0]).toBe("http://localhost:8080/v1/meta");
  });

  it("surfaces an RFC 9457 problem as OrbitPayError", async () => {
    const problem = { type: "urn:orbitpay:problem:not-found", title: "Not Found", status: 404, detail: "no such route", request_id: "abc" };
    const client = new OrbitPayClient({ baseUrl: "http://x", fetch: reply(problem, 404, "application/problem+json") });

    const err = await client.getMeta().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(OrbitPayError);
    expect((err as OrbitPayError).status).toBe(404);
    expect((err as OrbitPayError).problem).toEqual(problem);
    expect((err as OrbitPayError).message).toBe("no such route");
  });

  it("still throws a typed error when the server sends something that is not a problem", async () => {
    const client = new OrbitPayClient({ baseUrl: "http://x", fetch: reply("<html>bad gateway</html>", 502, "text/html") });

    const err = await client.getMeta().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(OrbitPayError);
    expect((err as OrbitPayError).status).toBe(502);
    expect((err as OrbitPayError).problem).toBeUndefined();
  });

  it("wraps transport failures with status 0 and keeps the cause", async () => {
    const boom = new TypeError("fetch failed");
    const client = new OrbitPayClient({ baseUrl: "http://x", fetch: vi.fn().mockRejectedValue(boom) as unknown as typeof fetch });

    const err = await client.getMeta().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(OrbitPayError);
    expect((err as OrbitPayError).status).toBe(0);
    expect((err as OrbitPayError).cause).toBe(boom);
  });
});
