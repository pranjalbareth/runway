// The shapes the Go side sends, and the one function that asks for them.
// They are the Kubernetes objects themselves, so the names match api/v1alpha1.

export type AddonName = 'postgres' | 'bucket' | 'queue' | 'table' | 'topic';
export type EnvVar = { name: string; value?: string };
export type Meta = { name: string; creationTimestamp?: string };

export type Template = {
  metadata: Meta;
  spec: {
    title?: string;
    description?: string;
    icon?: string;
    category?: string;
    /** Environments bring their own components. */
    custom?: boolean;
    tags?: string[];
    components: { name: string; image: string; port: number; replicas?: number; command?: string[]; env?: EnvVar[] }[];
    entry?: string;
    sizes: { name: string; cpu: string; memory: string; pods: number }[];
    maxReplicas?: number;
    allowPublicURL?: boolean;
    addons?: { name: AddonName; always?: boolean }[];
    maxTTL: string;
    maxLifetime: string;
  };
};

export type Item = { kind: string; name: string; why: string };
export type CatalogItem = { template: Template; creates: Item[] | null; missing?: string; yaml: string };

export type Override = { name: string; image?: string; port?: number; command?: string[]; replicas?: number; env?: EnvVar[] };
export type EnvironmentSpec = {
  template: string;
  owner?: string;
  ttl?: string;
  size?: string;
  publicURL?: boolean;
  addons?: AddonName[];
  components?: Override[];
};
export type Environment = {
  metadata: Meta;
  spec: EnvironmentSpec;
  status?: {
    phase?: string;
    expiresAt?: string;
    namespace?: string;
    url?: string;
    externalURL?: string;
    addons?: { name: AddonName; backend?: string; ready: boolean; message?: string; secretName?: string }[];
    conditions?: { type: string; status: string; message: string }[];
  };
};
export type Checked = {
  environment: Environment;
  creates: Item[];
  missing?: string;
  yaml: string;
  /** Set when a dry run found that the cluster would refuse this. */
  problem?: { message: string; fields?: Record<string, string> };
};

export type Entry = {
  id: number;
  time: string;
  actor: string;
  action: string;
  object: { kind: string; name: string; namespace?: string };
  backend?: string;
  via?: string;
  result: string;
  reason?: string;
  message: string;
  started?: string;
  finished?: string;
  duration?: string;
  config?: Record<string, string>;
  changes?: { field: string; from?: string; to?: string }[];
};
export type Line = Entry & { record?: string; environment?: string; ended?: boolean };

export type EnvironmentRecord = {
  metadata: Meta;
  spec: {
    environment: string;
    template: string;
    owner?: string;
    size?: string;
    publicURL?: boolean;
    addons?: { name: AddonName; backend?: string }[];
    created: string;
    ended?: string;
    outcome?: string;
    endedBy?: string;
    objects?: { kind: string; name: string; config?: Record<string, string> }[];
    entries?: Entry[];
    droppedEntries?: number;
    logsSecret?: string;
    logsNamespace?: string;
  };
};

export type Pod = { name: string; component?: string; phase: string; ready: boolean; restarts: number; problem?: string };
export type Detail = {
  environment: Environment;
  template?: Template;
  record?: EnvironmentRecord;
  components: { name: string; image: string; port: number; replicas: number }[];
  entry?: string;
  pods: Pod[];
  quota: { name: string; used: string; hard: string; share: number }[];
  private?: string;
  yaml: string;
};
export type KubernetesEvent = { time: string; type: string; reason: string; object: string; message: string; count: number };

export type Connection = {
  name: string;
  state: 'Connected' | 'Offline' | 'NotSetUp';
  message?: string;
  details?: Record<string, string>;
  lastChecked: string;
  lastWorked?: string;
};
export type Connections = {
  spec?: { cloudBackend?: string };
  status?: {
    connections?: Connection[];
    changes?: { time: string; what: string; from?: string; to: string; user?: string; message: string }[];
  };
};

export type Session = { user: string; name: string; devLogin: boolean; admin: boolean; limit: number };

/** What went wrong, as a sentence, with one message per field of a form. */
export class Problem extends Error {
  status: number;
  fields: Record<string, string>;
  constructor(status: number, message: string, fields: Record<string, string> = {}) {
    super(message);
    this.status = status;
    this.fields = fields;
  }
}

export async function api<T>(path: string, method = 'GET', body?: unknown, signal?: AbortSignal): Promise<T> {
  let res: Response;
  try {
    res = await fetch(`/api/${path}`, {
      method,
      signal,
      // Browsers do not let another site send this header, so the server
      // knows that the request came from this page.
      headers: { 'X-Runway-Request': '1', ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch (e) {
    if (signal?.aborted) throw e;
    throw new Problem(0, 'The portal does not answer. It may be restarting.');
  }
  const answer: unknown = await res.json().catch(() => ({}));
  if (res.ok) return answer as T;
  const { message, fields } = answer as { message?: string; fields?: Record<string, string> };
  throw new Problem(res.status, message ?? `The portal answered with an error (${res.status}).`, fields);
}

export const problemText = (e: unknown) => (e instanceof Error ? e.message : String(e));
