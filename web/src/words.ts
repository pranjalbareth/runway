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
  table: 'DynamoDB table',
  topic: 'SNS topic',
};

export const addonAbout: Record<AddonName, string> = {
  postgres: 'A database server of its own',
  bucket: 'Stores files',
  queue: 'Holds work until a program does it, with a dead-letter queue',
  table: 'Stores items by key, with no server to look after',
  topic: 'Announces events. A queue in the same environment gets every one',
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

/** What a template is made of, for the chips on its card. */
export function partsOf(t: Template): string[] {
  const parts = (t.spec.addons ?? []).filter((a) => a.always).map((a) => ({ postgres: 'Postgres', bucket: 'S3', queue: 'SQS', table: 'DynamoDB', topic: 'SNS' })[a.name]);
  if (t.spec.components.some((c) => /(^|\/)redis[:@]/.test(c.image))) parts.push('Redis');
  return parts;
}

// --- the form ---------------------------------------------------------------

export type Form = {
  name: string;
  amount: string;
  unit: 'h' | 'm';
  size: string;
  publicURL: boolean;
  addons: AddonName[];
  components: Part[];
};
/** The id only tells the parts of a form apart while their names change. */
export type Part = { id: number; name: string; image: string; port: string; command: string; replicas: string; env: string };

let ids = 0;
export const newPart = (p: Partial<Part>): Part => ({ name: '', image: '', port: '8080', command: '', replicas: '1', env: '', ...p, id: ++ids });

/** A free name to start with, such as "short-links-x7k2". */
export function suggestName(t: Template): string {
  const letters = 'abcdefghjkmnpqrstuvwxyz23456789';
  const end = Array.from(crypto.getRandomValues(new Uint8Array(4)), (n) => letters[n % letters.length]).join('');
  return `${t.spec.custom ? 'my-app' : t.metadata.name.slice(0, 35).replace(/-+$/, '')}-${end}`;
}

/** A form with the template's own values, or those of an existing environment. */
export function newForm(t: Template, name: string, spec?: EnvironmentSpec, open = true): Form {
  const longest = seconds(t.spec.maxTTL);
  const hours = Math.min(8, Math.floor(longest / 3600));
  return {
    name,
    amount: String(hours || Math.floor(longest / 60)),
    unit: hours ? 'h' : 'm',
    size: spec?.size ?? t.spec.sizes[0]?.name ?? '',
    publicURL: spec ? spec.publicURL ?? false : open && (t.spec.allowPublicURL ?? false),
    addons: spec?.addons ?? [],
    components: (t.spec.custom && spec?.components?.length ? spec.components : t.spec.components).map((c) => {
      const from = t.spec.components.find((one) => one.name === c.name);
      const o = spec?.components?.find((one) => one.name === c.name);
      return newPart({
        name: c.name,
        image: o?.image ?? c.image,
        port: String(o?.port ?? c.port ?? ''),
        command: joinWords(o?.command ?? (t.spec.custom ? c.command : undefined) ?? []),
        replicas: String(o?.replicas ?? from?.replicas ?? 1),
        env: (o?.env ?? []).map((v) => `${v.name}=${v.value ?? ''}`).join('\n'),
      });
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

/** Splits a command the way a shell would: quotes keep words together. */
export function splitWords(text: string): string[] {
  return [...text.matchAll(/(?:[^\s"']+|"[^"]*"|'[^']*')+/g)].map(([word]) => word.replace(/"([^"]*)"|'([^']*)'/g, (_, a?: string, b?: string) => a ?? b ?? ''));
}
export const joinWords = (words: string[]) => words.map((w) => (/^[^\s"']+$/.test(w) ? w : w.includes("'") ? `"${w}"` : `'${w}'`)).join(' ');

/** Only what differs from the template, so later changes to it still arrive. */
export function toSpec(t: Template, f: Form): EnvironmentSpec {
  const components: Override[] = [];
  for (const c of f.components) {
    if (t.spec.custom) {
      // Nothing to differ from: these are whole components.
      const [command, env] = [splitWords(c.command), readEnv(c.env)];
      components.push({
        name: c.name.trim(), image: c.image.trim(), port: Number(c.port) || 0, replicas: Number(c.replicas) || 0,
        ...(command.length ? { command } : {}), ...(env.length ? { env } : {}),
      });
      continue;
    }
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
  const path = `spec.components[${at}]`;
  // A name that is there twice is reported for the component as a whole.
  return Object.entries(fields).find(([field]) => at >= 0 && (field.startsWith(`${path}.${input}`) || (input === 'name' && field === path)))?.[1];
}
