// Small functions that turn values into words. They have no state.
import type { AddonName, Connections, EnvVar, EnvironmentSpec, Override, Template } from './api.ts';

/** Seconds in a Go duration such as "8h0m0s" or "1h30m". */
export function seconds(duration: string): number {
  const unit: Record<string, number> = { h: 3600, m: 60, s: 1 };
  let sum = 0;
  for (const [, n, u] of duration.matchAll(/([\d.]+)(h|m|s)/g)) sum += Number(n) * (unit[u ?? ''] ?? 0);
  return sum;
}

/** "3d 4h", "8h", "1h 30m", "12s": at most two parts. */
export function spoken(secs: number): string {
  const s = Math.max(0, Math.round(secs));
  const parts: [number, string][] = [[Math.floor(s / 86400), 'd'], [Math.floor(s / 3600) % 24, 'h'], [Math.floor(s / 60) % 60, 'm'], [s % 60, 's']];
  const first = parts.findIndex(([n]) => n > 0);
  if (first < 0) return '0s';
  return parts.slice(first, first + 2).filter(([n]) => n > 0).map(([n, u]) => `${n}${u}`).join(' ');
}

export const lasting = (duration: string) => spoken(seconds(duration));

/** A username without the prefix that says how somebody signed in. */
export const person = (user = 'unknown') => user.replace(/^[a-z]+:/, '');

export const addonWords: Record<AddonName, string> = {
  postgres: 'Postgres database',
  bucket: 'S3 bucket',
  queue: 'SQS queue',
};

export const cloudWords: Record<string, string> = { cluster: 'this cluster', mockcloud: 'MockCloud', aws: 'AWS' };

/** Which connections a template can need, by the name in Connections. */
export function needs(t: Template, cloud: string | undefined): { name: string; always: boolean }[] {
  const out = new Map<string, boolean>();
  const add = (name: string, always: boolean) => out.set(name, always || (out.get(name) ?? false));
  if (t.spec.allowPublicURL) add('public-urls', false);
  for (const a of t.spec.addons ?? []) {
    add('crossplane', a.always ?? false);
    if (a.name !== 'postgres') add(cloud === 'aws' ? 'aws' : 'mockcloud', a.always ?? false);
  }
  return [...out].map(([name, always]) => ({ name, always }));
}

export const connectionWords: Record<string, string> = {
  kubernetes: 'Kubernetes', 'public-urls': 'Public URLs', crossplane: 'Crossplane', mockcloud: 'MockCloud', aws: 'AWS',
};

/** The connections somebody should look at. "Not set up" is not trouble. */
export const offline = (c: Connections | undefined) =>
  (c?.status?.connections ?? []).filter((one) => one.state === 'Offline').map((one) => connectionWords[one.name] ?? one.name);

// --- the form ---------------------------------------------------------------

export type Form = {
  name: string;
  amount: string;
  unit: 'h' | 'm';
  size: string;
  publicURL: boolean;
  addons: AddonName[];
  components: { name: string; image: string; replicas: string; env: string }[];
};

/** A form with the template's own values, or those of an existing environment. */
export function newForm(t: Template, name = '', spec?: EnvironmentSpec): Form {
  const longest = seconds(t.spec.maxTTL);
  const hours = Math.min(8, Math.floor(longest / 3600));
  return {
    name,
    amount: String(hours || Math.floor(longest / 60)),
    unit: hours ? 'h' : 'm',
    size: spec?.size ?? t.spec.sizes[0]?.name ?? '',
    publicURL: spec?.publicURL ?? false,
    addons: spec?.addons ?? [],
    components: t.spec.components.map((c) => {
      const o = spec?.components?.find((one) => one.name === c.name);
      return {
        name: c.name,
        image: o?.image ?? c.image,
        replicas: String(o?.replicas ?? c.replicas ?? 1),
        env: (o?.env ?? []).map((v) => `${v.name}=${v.value ?? ''}`).join('\n'),
      };
    }),
  };
}

/** One NAME=value per line. */
export function readEnv(text: string): EnvVar[] {
  return text.split('\n').filter((l) => l.trim()).map((l) => {
    const at = l.indexOf('=');
    return at < 0 ? { name: l.trim(), value: '' } : { name: l.slice(0, at).trim(), value: l.slice(at + 1) };
  });
}

/** Only what differs from the template, so later changes to it still arrive. */
export function toSpec(t: Template, f: Form): EnvironmentSpec {
  const components: Override[] = [];
  for (const c of f.components) {
    const from = t.spec.components.find((one) => one.name === c.name);
    const o: Override = { name: c.name };
    if (c.image.trim() && c.image.trim() !== from?.image) o.image = c.image.trim();
    if (c.replicas !== '' && Number(c.replicas) !== (from?.replicas ?? 1)) o.replicas = Number(c.replicas);
    const env = readEnv(c.env);
    if (env.length) o.env = env;
    if (Object.keys(o).length > 1) components.push(o);
  }
  return {
    template: t.metadata.name, ttl: `${Number(f.amount) || 0}${f.unit}`, size: f.size, publicURL: f.publicURL, addons: f.addons, components,
  };
}

/**
 * The server names fields by their place in the request. This finds the
 * message for one input, for example ("web", "image").
 */
export function componentError(fields: Record<string, string>, spec: EnvironmentSpec, component: string, input: string) {
  const at = spec.components?.findIndex((o) => o.name === component) ?? -1;
  const path = `spec.components[${at}].${input}`;
  return Object.entries(fields).find(([field]) => at >= 0 && field.startsWith(path))?.[1];
}
