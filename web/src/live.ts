// The one event stream this page keeps open, and the hooks that use it.
//
// The stream says that something changed, not what it looks like now. A page
// then reads it again. So a lost event can never leave a wrong value on the
// screen for good: after every reconnect the server sends "resync", and
// everything visible is read once more.
import { useEffect, useState, useSyncExternalStore } from 'react';
import { api, Problem, type Entry } from './api.ts';

type Changed = { kind: string; name?: string };
type NewEntry = { record: string; environment: string; entry: Entry };

const changes = new Set<(c: Changed) => void>();
const entries = new Set<(e: NewEntry) => void>();
const states = new Set<() => void>();
let live = false;

function setLive(now: boolean) {
  live = now;
  states.forEach((tell) => { tell(); });
}

/** Opens the stream. Returns how to close it. */
export function connect(): () => void {
  const source = new EventSource('/api/events');
  const read = (e: Event) => JSON.parse((e as MessageEvent<string>).data) as unknown;
  source.addEventListener('resync', () => {
    setLive(true);
    changes.forEach((tell) => { tell({ kind: '' }); });
  });
  source.addEventListener('change', (e) => { const c = read(e) as Changed; changes.forEach((tell) => { tell(c); }); });
  source.addEventListener('entry', (e) => { const n = read(e) as NewEntry; entries.forEach((tell) => { tell(n); }); });
  source.onerror = () => { setLive(false); }; // the browser reconnects by itself
  return () => { source.close(); setLive(false); };
}

export const useIsLive = () => useSyncExternalStore((tell) => { states.add(tell); return () => states.delete(tell); }, () => live);

let onSignedOut = () => { /* set by App */ };
export const whenSignedOut = (f: () => void) => { onSignedOut = f; };

/** gone: the cluster answered that it does not exist, or not any more. */
type Loaded<T> = { data?: T; error?: string; gone?: boolean };

/**
 * Reads path now, and again whenever one of `on` changes: a kind such as
 * "connections", or a kind and a name such as "environment/pr-1".
 * `every` also reads it every so many seconds, for what sends no events.
 */
export function useLoad<T>(path: string, on: string[], every = 0): Loaded<T> {
  const [state, setState] = useState<Loaded<T> & { path: string }>({ path });
  const watched = on.join(' ');
  useEffect(() => {
    const stop = new AbortController();
    let waiting: ReturnType<typeof setTimeout> | undefined;
    const read = () => {
      waiting = undefined;
      api<T>(path, 'GET', undefined, stop.signal).then(
        (data) => { setState({ path, data }); },
        (e: unknown) => {
          if (stop.signal.aborted) return;
          if (e instanceof Problem && e.status === 401) onSignedOut();
          const gone = e instanceof Problem && e.status === 404;
          // Stop asking for it. If it comes back, the event stream says so.
          if (gone) clearInterval(timer);
          // Keep showing the last good answer below the error.
          setState((old) => ({ path, data: old.path === path ? old.data : undefined, error: e instanceof Error ? e.message : String(e), gone }));
        },
      );
    };
    const names = watched.split(' ');
    const changed = (c: Changed) => {
      const mine = c.kind === '' || names.includes(c.kind) || names.includes(`${c.kind}/${c.name ?? ''}`);
      // Changes come in bursts. One read shortly after the first is enough.
      if (mine) waiting ??= setTimeout(read, 200);
    };
    const timer = every ? setInterval(read, every * 1000) : undefined;
    read();
    changes.add(changed);
    return () => {
      stop.abort();
      changes.delete(changed);
      clearTimeout(waiting);
      clearInterval(timer);
    };
  }, [path, watched, every]);
  return state.path === path ? state : {};
}

/** The entries of one log: those already read, and new ones as they are written. */
export function useEntries(record: string | undefined, known: Entry[] | undefined): Entry[] {
  const [fresh, setFresh] = useState<NewEntry[]>([]);
  useEffect(() => {
    const add = (n: NewEntry) => { if (n.record === record) setFresh((old) => [...old, n]); };
    entries.add(add);
    return () => { entries.delete(add); };
  }, [record]);
  const all = new Map((known ?? []).map((e) => [e.id, e]));
  for (const n of fresh) if (n.record === record) all.set(n.entry.id, n.entry);
  return [...all.values()].sort((a, b) => b.id - a.id);
}

/** The time, moving once a second. */
export function useNow(): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => { setNow(Date.now()); }, 1000);
    return () => { clearInterval(timer); };
  }, []);
  return now;
}

/** value, but only after it stopped changing for a moment. */
export function useSettled<T>(value: T, ms = 400): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => { setSettled(value); }, ms);
    return () => { clearTimeout(timer); };
  }, [value, ms]);
  return settled;
}
