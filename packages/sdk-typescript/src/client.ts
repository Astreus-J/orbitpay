/** Service description returned by `GET /v1/meta`. */
export interface Meta {
  service: string;
  version: string;
  api_version: string;
  network: string;
}

/** RFC 9457 problem details, the single error shape of the OrbitPay API. */
export interface Problem {
  type: string;
  title: string;
  status: number;
  detail?: string;
  request_id?: string;
}

/** Thrown for every non-2xx response and for transport failures. */
export class OrbitPayError extends Error {
  /** HTTP status, or 0 when no response was received. */
  readonly status: number;
  /** Parsed problem document when the server sent one. */
  readonly problem: Problem | undefined;

  constructor(message: string, status: number, problem?: Problem, options?: ErrorOptions) {
    super(message, options);
    this.name = "OrbitPayError";
    this.status = status;
    this.problem = problem;
  }
}

export interface ClientOptions {
  /** Base URL of the OrbitPay API, for example `http://localhost:8080`. */
  baseUrl: string;
  /** Custom fetch, mainly for tests. Defaults to the global `fetch`. */
  fetch?: typeof fetch;
  /** Per-request timeout in milliseconds. Defaults to 10 000. */
  timeoutMs?: number;
}

function isProblem(value: unknown): value is Problem {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return typeof v["type"] === "string" && typeof v["title"] === "string" && typeof v["status"] === "number";
}

/** Minimal OrbitPay API client. Payment operations arrive with the payment API (see the backlog). */
export class OrbitPayClient {
  readonly #baseUrl: string;
  readonly #fetch: typeof fetch;
  readonly #timeoutMs: number;

  constructor(options: ClientOptions) {
    this.#baseUrl = options.baseUrl.replace(/\/+$/, "");
    this.#fetch = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.#timeoutMs = options.timeoutMs ?? 10_000;
  }

  /** Returns the service description. */
  getMeta(): Promise<Meta> {
    return this.#get<Meta>("/v1/meta");
  }

  async #get<T>(path: string): Promise<T> {
    let res: Response;
    try {
      res = await this.#fetch(`${this.#baseUrl}${path}`, {
        method: "GET",
        headers: { Accept: "application/json" },
        signal: AbortSignal.timeout(this.#timeoutMs),
      });
    } catch (cause) {
      throw new OrbitPayError(`request to ${path} failed`, 0, undefined, { cause });
    }

    const body: unknown = await res.json().catch(() => undefined);
    if (!res.ok) {
      const problem = isProblem(body) ? body : undefined;
      throw new OrbitPayError(problem?.detail ?? problem?.title ?? `HTTP ${res.status}`, res.status, problem);
    }
    return body as T;
  }
}
