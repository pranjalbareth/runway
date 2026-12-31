import { useEffect, useRef, useState } from 'react';
import { api, problemText, type Detail, type KubernetesEvent, type Pod, type Session } from '../api.ts';
import { useEntries, useLoad } from '../live.ts';
import { go, Link } from '../router.tsx';
import { Ago, asLines, Badge, Empty, Entries, Facts, Loading, Page, Sure, TimeLeft, Trouble } from '../ui.tsx';
import { addonWords, cloudWords, lasting, person } from '../words.ts';

export function EnvironmentPage({ name, session }: { name: string; session: Session }) {
  // Pods send no events of their own here, so they are read every few seconds.
  const { data: d, error, gone } = useLoad<Detail>(`environments/${name}`, [`environment/${name}`, 'record'], 5);
  const entries = useEntries(d?.record?.metadata.name, d?.record?.spec.entries);
  const [trouble, setTrouble] = useState<string>();
  const [busy, setBusy] = useState(false);

  if (d && gone) {
    return <Page title={name}><Empty><p>{name} is gone.</p><p>What happened to it is in the <Link to="/archive">archive</Link>.</p></Empty></Page>;
  }
  if (!d) {
    return <Page title={name}>{error ? <Empty><p>{error}</p><p>If it has ended, its log is in the <Link to="/archive">archive</Link>.</p></Empty> : <Loading />}</Page>;
  }
  const env = d.environment;
  const mine = env.spec.owner === session.user;
  const phase = env.status?.phase ?? 'Pending';
  const ending = phase === 'Deleting' || phase === 'Expiring';
  const ready = env.status?.conditions?.find((c) => c.type === 'Ready');
  const act = (work: Promise<unknown>) => {
    setBusy(true);
    setTrouble(undefined);
    work.catch((e: unknown) => { setTrouble(problemText(e)); }).finally(() => { setBusy(false); });
  };
  const ns = env.status?.namespace ?? `env-${name}`;

  return (
    <Page title={name}
      lead={<><Badge text={phase} /> {person(env.spec.owner)}&apos;s {env.spec.template}, <TimeLeft until={env.status?.expiresAt} /></>}
      actions={!ending && (mine || env.status?.externalURL) && (
        <>
          {env.status?.externalURL && <a className="button primary" href={env.status.externalURL} target="_blank" rel="noreferrer">Open it</a>}
          {mine && <>
          <Extend busy={busy} onExtend={(by) => { act(api(`environments/${name}/extend`, 'POST', { by })); }} />
          <button type="button" onClick={() => { go(`/environments/${name}/customize`); }}>Customize</button>
          <Sure label="Delete" question={`Delete ${name} and everything in it?`} yes="Yes, delete" busy={busy} onYes={() => { act(api(`environments/${name}`, 'DELETE')); }} />
          </>}
        </>
      )}
      command={[`kubectl runway activity ${name} -f`, `kubectl runway describe ${name}`, `kubectl -n ${ns} get pods,services,httproutes`, `kubectl runway extend ${name} 1h`, `kubectl runway delete ${name}`]}>
      <Trouble text={trouble ?? (error && `${error} What you see may be old.`)} />
      <div className="split">
        <section className="panel" aria-label="Live activity">
          <h2>{ending ? 'Being taken down' : phase === 'Ready' ? 'Everything is up' : 'Being built'}</h2>
          {ready?.status === 'False' && !ending && <p className="warn">{ready.message}</p>}
          <div className="tall" tabIndex={0} role="region" aria-label="Log entries, newest first"><Entries of={asLines(entries)} live /></div>
          {d.record?.spec.droppedEntries ? <p className="muted">{d.record.spec.droppedEntries} old repairs were dropped to make room.</p> : null}
        </section>
        <div className="stack">
          <section className="panel">
            <h2>How to reach it</h2>
            <Facts of={{
              'From a browser': env.status?.externalURL && <a href={env.status.externalURL} target="_blank" rel="noreferrer">{env.status.externalURL}</a>,
              'From inside': env.status?.url,
            }} />
            {!env.status?.externalURL && <p className="muted">{env.spec.publicURL ? 'The public address appears here when the gateway accepts it.' : 'It has no public URL. Customize it to add one.'}</p>}
            {env.status?.url && !env.status.externalURL && <pre tabIndex={0}>{`kubectl -n ${ns} port-forward service/${d.entry ?? 'web'} 8000:${d.components.find((c) => c.name === d.entry)?.port ?? 80}`}</pre>}
          </section>
          <Quota d={d} />
          {env.status?.addons && env.status.addons.length > 0 && <section className="panel addons">
            <h2>Databases and cloud services</h2>
            {env.status.addons.map((a) => <div key={a.name}>
              <div className="card-title"><h3>{addonWords[a.name]}</h3><Badge text={a.ready ? 'Ready' : 'Pending'} /></div>
              <p className="muted small">{a.ready ? cloudWords[a.backend ?? ''] : a.message ?? 'Being created'}</p>
              {a.secretName && a.ready && !d.private && <Credentials env={name} secrets={a.name === 'postgres' ? [a.secretName] : [a.secretName, 'cloud']} ns={ns} />}
            </div>)}
          </section>}
        </div>
      </div>
      <Inside d={d} name={name} ns={ns} />
      <details className="panel"><summary>YAML</summary><pre tabIndex={0}>{d.yaml}</pre></details>
    </Page>
  );
}

function Extend({ busy, onExtend }: { busy: boolean; onExtend: (by: string) => void }) {
  const [by, setBy] = useState('1h');
  return (
    <span className="sure">
      <select aria-label="Extend by" value={by} onChange={(e) => { setBy(e.target.value); }} style={{ width: 'auto' }}>
        {['30m', '1h', '2h', '4h', '8h'].map((o) => <option key={o} value={o}>{lasting(o)}</option>)}
      </select>
      <button type="button" disabled={busy} onClick={() => { onExtend(by); }}>Extend</button>
    </span>
  );
}

const quotaWords: Record<string, string> = { 'requests.cpu': 'CPU', 'requests.memory': 'Memory', 'limits.cpu': 'CPU limit', 'limits.memory': 'Memory limit', pods: 'Pods' };

function Quota({ d }: { d: Detail }) {
  if (d.quota.length === 0) return null;
  return (
    <section className="panel">
      <h2>What it uses of its limits</h2>
      {d.quota.map((q) => (
        <div key={q.name}>
          <div>{quotaWords[q.name] ?? q.name}: <span className="mono">{q.used} of {q.hard}</span></div>
          <div className={q.share > 0.95 ? 'bar full' : 'bar'}><i style={{ width: `${Math.min(100, q.share * 100)}%` }} /></div>
        </div>
      ))}
    </section>
  );
}

/** What the owner sees inside the namespace. */
function Inside({ d, name, ns }: { d: Detail; name: string; ns: string }) {
  const [pod, setPod] = useState<string>();
  const rules = d.record?.spec.objects?.filter((o) => o.kind === 'NetworkPolicy' || o.kind === 'HTTPRoute') ?? [];
  if (d.private) return <Empty><p>{d.private} The log above is open to everybody.</p></Empty>;
  return (
    <>
      <section className="panel">
        <h2>Components</h2>
        <div className="scroll" tabIndex={0} role="region" aria-label="Components and pods">
          <table>
            <thead><tr><th>Component</th><th>Image</th><th>Pod</th><th>State</th><th>Restarts</th><th>Logs</th></tr></thead>
            <tbody>
              {d.components.flatMap((c) => {
                const pods: (Pod | undefined)[] = d.pods.filter((p) => p.component === c.name);
                return (pods.length ? pods : [undefined]).map((p) => <PodRow key={p?.name ?? c.name} component={c.name} image={c.image} pod={p} open={pod === p?.name} onLogs={setPod} />);
              })}
              {d.pods.filter((p) => !d.components.some((c) => c.name === p.component)).map((p) => <PodRow key={p.name} component="add-on" image="" pod={p} open={pod === p.name} onLogs={setPod} />)}
            </tbody>
          </table>
        </div>
        {pod && <Logs key={pod} env={name} pod={pod} ns={ns} onClose={() => { setPod(undefined); }} />}
      </section>
      {rules.length > 0 && (
        <section className="panel">
          <h2>Who can reach it</h2>
          {rules.map((o) => <div key={o.kind + o.name}><h3>{o.kind === 'HTTPRoute' ? 'Public route' : `Network rule ${o.name}`}</h3><Facts of={o.config ?? {}} /></div>)}
        </section>
      )}
      <RawEvents name={name} ns={ns} />
    </>
  );
}

function PodRow({ component, image, pod, open, onLogs }: { component: string; image: string; pod?: Pod; open: boolean; onLogs: (pod?: string) => void }) {
  return (
    <tr>
      <td>{component}</td><td className="mono">{image}</td><td className="mono">{pod?.name ?? 'not started'}</td>
      <td>{pod && <Badge text={pod.ready ? 'Ready' : pod.phase} />}{pod?.problem && <div className="wrong">{pod.problem}</div>}</td>
      <td>{pod?.restarts}</td>
      <td>{pod && <button type="button" className="quiet" aria-expanded={open} aria-label={`${open ? 'Hide' : 'Show'} logs of ${pod.name}`} onClick={() => { onLogs(open ? undefined : pod.name); }}>{open ? 'Hide' : 'Show'}</button>}</td>
    </tr>
  );
}

/** A container's output, live. */
function Logs({ env, pod, ns, onClose }: { env: string; pod: string; ns: string; onClose: () => void }) {
  const [text, setText] = useState('');
  const [state, setState] = useState('Reading…');
  const box = useRef<HTMLPreElement>(null);
  useEffect(() => {
    const stop = new AbortController();
    const read = async () => {
      const res = await fetch(`/api/environments/${env}/logs/${pod}`, { signal: stop.signal });
      if (!res.ok || !res.body) {
        const { message } = (await res.json()) as { message: string };
        setState(message);
        return;
      }
      setState('Live');
      const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        setText((old) => (old + value).slice(-100_000)); // a chatty program must not fill the browser
      }
      setState('The container stopped');
    };
    read().catch((e: unknown) => { if (!stop.signal.aborted) setState(problemText(e)); });
    return () => { stop.abort(); };
  }, [env, pod]);
  useEffect(() => { box.current?.scrollTo(0, box.current.scrollHeight); }, [text]);
  return (
    <div>
      <div className="command-head"><span role="status">{state}</span><code>kubectl -n {ns} logs -f {pod}</code><button type="button" className="quiet" onClick={onClose}>Close</button></div>
      <pre ref={box} tabIndex={0} aria-label={`Log of ${pod}`}>{text || 'It has not written anything yet.'}</pre>
    </div>
  );
}

/** Logins are read from the cluster only when somebody asks. */
function Credentials({ env, secrets, ns }: { env: string; secrets: string[]; ns: string }) {
  const [values, setValues] = useState<Record<string, string>>();
  const [trouble, setTrouble] = useState<string>();
  const show = () => {
    Promise.all(secrets.map((s) => api<Record<string, string>>(`environments/${env}/credentials/${s}`))).then(
      (all) => { setValues(Object.assign({}, ...all) as Record<string, string>); },
      (e: unknown) => { setTrouble(problemText(e)); },
    );
  };
  return (
    <>
      <Trouble text={trouble} />
      {values && <Facts of={values} />}
      <div><button type="button" onClick={values ? () => { setValues(undefined); } : show}>{values ? 'Hide the connection details' : 'Show the connection details'}</button></div>
      <p className="hint">Your programs already have these as environment variables. <code className="mono">kubectl -n {ns} get secret {secrets[0]}</code></p>
    </>
  );
}

function RawEvents({ name, ns }: { name: string; ns: string }) {
  const [open, setOpen] = useState(false);
  return (
    <details className="panel" onToggle={(e) => { setOpen(e.currentTarget.open); }}>
      <summary>Raw Kubernetes events</summary>
      {open && <EventTable name={name} />}
      <pre tabIndex={0}>{`kubectl -n ${ns} get events --sort-by=.lastTimestamp`}</pre>
    </details>
  );
}

function EventTable({ name }: { name: string }) {
  const { data, error } = useLoad<KubernetesEvent[]>(`environments/${name}/events`, [], 5);
  if (!data) return error ? <Trouble text={error} /> : <Loading />;
  return (
    <div className="scroll" tabIndex={0} role="region" aria-label="Kubernetes events">
      <table>
        <thead><tr><th>When</th><th>Object</th><th>Reason</th><th>Message</th></tr></thead>
        <tbody>{data.map((e, n) => <tr key={n}><td><Ago at={e.time} /></td><td className="mono">{e.object}</td><td>{e.reason}{e.count > 1 && ` ×${e.count}`}</td><td>{e.message}</td></tr>)}</tbody>
      </table>
    </div>
  );
}
