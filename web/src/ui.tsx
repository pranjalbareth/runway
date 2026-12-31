// The pieces that several pages share.
import { useEffect, useRef, useState, type ReactNode } from 'react';
import type { Entry, Item, Line, Template } from './api.ts';
import { Link } from './router.tsx';
import { useNow } from './live.ts';
import { addonWords, cloudWords, person, spoken } from './words.ts';

/** One page: its heading, what goes next to it, and its kubectl command. */
export function Page({ title, lead, actions, command, children }: {
  title: string; lead?: ReactNode; actions?: ReactNode; command?: string | string[]; children: ReactNode;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    document.title = `${title} · Runway`;
    // After a click on a link, a screen reader and the Tab key start here.
    heading.current?.focus({ preventScroll: true });
  }, [title]);
  return (
    <main id="main">
      <header className="page-head">
        <div>
          <h1 ref={heading} tabIndex={-1}>{title}</h1>
          {lead && <p className="lead">{lead}</p>}
        </div>
        {actions && <div className="actions">{actions}</div>}
      </header>
      {children}
      {command && <Command text={command} />}
    </main>
  );
}

/** The same thing on the command line. */
export function Command({ text }: { text: string | string[] }) {
  const [copied, setCopied] = useState(false);
  const all = Array.isArray(text) ? text.join('\n') : text;
  return (
    <section className="command" aria-label="The same with kubectl">
      <div className="command-head">
        <span>The same with kubectl</span>
        <button type="button" className="quiet" onClick={() => {
          void navigator.clipboard.writeText(all).then(() => { setCopied(true); setTimeout(() => { setCopied(false); }, 1500); });
        }}>{copied ? 'Copied' : 'Copy'}</button>
      </div>
      <pre tabIndex={0}>{all}</pre>
    </section>
  );
}

export const Trouble = ({ text }: { text?: string }) => (text ? <p className="trouble" role="alert">{text}</p> : null);
export const Loading = () => <p className="muted" role="status">Reading from the cluster…</p>;
export const Empty = ({ children }: { children: ReactNode }) => <div className="empty">{children}</div>;

const tones: Record<string, string> = {
  Ready: 'good', Connected: 'good', Created: 'good', Closed: 'plain', Requested: 'plain', Extended: 'plain', Edited: 'plain', Changed: 'plain',
  Provisioning: 'busy', Pending: 'busy', Repaired: 'busy', Expiring: 'busy', Deleting: 'busy',
  Offline: 'bad', Failed: 'bad', Deleted: 'plain', Expired: 'plain',
};
export const Badge = ({ text }: { text: string }) => <span className={`badge ${tones[text] ?? 'plain'}`}>{text}</span>;

export function TimeLeft({ until }: { until?: string }) {
  const now = useNow();
  if (!until) return <>not known yet</>;
  const left = (Date.parse(until) - now) / 1000;
  return <time dateTime={until} title={new Date(until).toLocaleString()}>{left > 0 ? `${spoken(left)} left` : 'time is up'}</time>;
}

export function Ago({ at }: { at?: string }) {
  const now = useNow();
  if (!at) return <>never</>;
  return <time dateTime={at} title={new Date(at).toLocaleString()}>{spoken((now - Date.parse(at)) / 1000)} ago</time>;
}

/** Names and values, for example the settings of an object. */
export function Facts({ of, mono = true }: { of: Record<string, ReactNode>; mono?: boolean }) {
  return (
    <dl className={mono ? 'facts mono-values' : 'facts'}>
      {Object.entries(of).filter(([, v]) => v !== undefined && v !== '' && v !== false).map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}
    </dl>
  );
}

const clock = (at?: string) => (at ? new Date(at).toLocaleString() : undefined);

/** Log entries. Each opens to show its configuration and times. */
export function Entries({ of, live = false }: { of: Line[]; live?: boolean }) {
  const [shown, setShown] = useState(100);
  const today = new Date().toDateString();
  return (
    <>
      <ol className={live ? 'log live' : 'log'} aria-live={live ? 'polite' : undefined} aria-relevant="additions">
        {of.slice(0, shown).map((e) => <LogLine key={`${e.record ?? ''}/${e.id}/${e.time}`} e={e} today={today} />)}
      </ol>
      {of.length > shown && <button type="button" onClick={() => { setShown(shown + 200); }}>Show more ({of.length - shown} left)</button>}
    </>
  );
}

function LogLine({ e, today }: { e: Line; today: string }) {
  const at = new Date(e.time);
  return (
    <li>
      <details>
        <summary>
          <time dateTime={e.time}>{at.toDateString() === today ? '' : `${at.toLocaleDateString(undefined, { month: 'short', day: 'numeric' })} `}{at.toLocaleTimeString()}</time>
          <Badge text={e.action} />
          <span className="sentence">{e.environment && <b>{e.environment}: </b>}{e.message}</span>
        </summary>
        <EntryDetail e={e} />
      </details>
    </li>
  );
}

function EntryDetail({ e }: { e: Line }) {
  return (
    <div className="entry-detail">
      <Facts mono={false} of={{
        'Who did it': person(e.actor),
        Why: e.reason,
        What: `${e.object.kind} ${e.object.name}${e.object.namespace ? ` in ${e.object.namespace}` : ''}`,
        'Runs on': e.backend && (cloudWords[e.backend] ?? e.backend),
        'Made by': e.via === 'crossplane' ? 'Crossplane, asked by Runway' : e.via && 'Runway directly',
        Started: clock(e.started), Finished: clock(e.finished), 'How long it took': e.duration,
        Result: e.result,
        'Full log': e.environment && (e.ended && e.record ? <Link to={`/archive/${e.record}`}>{e.environment}</Link> : <Link to={`/environments/${e.environment}`}>{e.environment}</Link>),
      }} />
      {e.changes?.length ? (
        <table>
          <thead><tr><th>Setting</th><th>Before</th><th>After</th></tr></thead>
          <tbody>{e.changes.map((c) => <tr key={c.field}><td>{c.field}</td><td className="mono">{c.from ?? '–'}</td><td className="mono">{c.to ?? '–'}</td></tr>)}</tbody>
        </table>
      ) : null}
      {e.config && Object.keys(e.config).length > 0 && <><p className="subhead">Configuration</p><Facts of={e.config} /></>}
    </div>
  );
}

export const asLines = (entries: Entry[]): Line[] => entries;

/** Everything Runway will create, in the order it does it. */
export function Creates({ items }: { items: Item[] }) {
  return (
    <ol className="creates">
      {items.map((i, n) => <li key={n}><span className="kind">{i.kind}</span><span className="mono">{i.name}</span><span className="muted">{i.why}</span></li>)}
    </ol>
  );
}

/** The components and add-ons of a template, and how traffic gets in. */
export function Diagram({ t, publicURL = false }: { t: Template; publicURL?: boolean }) {
  const entry = t.spec.entry ?? t.spec.components[0]?.name;
  const others = t.spec.components.filter((c) => c.name !== entry);
  const first = t.spec.components.find((c) => c.name === entry);
  const box = (name: string, sub: string, kind: string) => <li key={name} className={`box ${kind}`}><b>{name}</b><span>{sub}</span></li>;
  return (
    <figure className="diagram">
      <ul>{box(publicURL ? 'the internet' : 'visitors', t.spec.allowPublicURL ? 'if you want a public URL' : 'inside the cluster only', 'outside')}</ul>
      <ul>{first && box(first.name, first.image, 'component')}</ul>
      {others.length > 0 && <ul>{others.map((c) => box(c.name, c.image, 'component'))}</ul>}
      {t.spec.addons?.length ? <ul>{t.spec.addons.map((a) => box(a.name, addonWords[a.name] + (a.always ? '' : ', optional'), 'addon'))}</ul> : null}
      <figcaption>Everything after the first box lives in the environment&apos;s own private namespace.</figcaption>
    </figure>
  );
}

const glyphs: Record<string, string> = {
  beacon: 'M12 21V11M8 21h8M12 7.5a1.5 1.5 0 1 0 0 .01M7 11a6 6 0 0 1 0-8M17 11a6 6 0 0 0 0-8',
  hangar: 'M3 20V11a9 7 0 0 1 18 0v9M7 20v-7h10v7M12 13v7M3 20h18',
  squadron: 'M12 3l3 7h-6zM5 13l3 7H2zM19 13l3 7h-6z',
  tower: 'M9 21l1-10h4l1 10M6 5h12l-2 6H8zM12 5V2',
  cargo: 'M3 8l9-5 9 5v8l-9 5-9-5zM3 8l9 5 9-5M12 13v8',
  cascade: 'M3 5h8v5h5v5h5v5M3 5v3M11 10H7M16 15h-4',
};
export const Icon = ({ name }: { name?: string }) => (
  <svg className="icon" viewBox="0 0 24 24" aria-hidden="true"><path d={glyphs[name ?? ''] ?? 'M4 4h16v16H4zM4 12h16M12 4v16'} /></svg>
);

/** A button that asks once more before it does something final. */
export function Sure({ label, question, yes, busy, onYes }: { label: string; question: string; yes: string; busy: boolean; onYes: () => void }) {
  const [asking, setAsking] = useState(false);
  if (!asking) return <button type="button" className="danger" onClick={() => { setAsking(true); }}>{label}</button>;
  return (
    <span className="sure" role="group" aria-label={question}>
      <span>{question}</span>
      <button type="button" className="danger" autoFocus disabled={busy} onClick={onYes}>{yes}</button>
      <button type="button" onClick={() => { setAsking(false); }}>Keep it</button>
    </span>
  );
}
