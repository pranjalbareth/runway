// One page for a new environment and for changing an existing one. A new one
// starts complete: one click creates it. While you change something, the
// cluster checks the request with a server-side dry run: the same webhooks and
// policies as the real thing, so the form knows no rules itself.
import { useEffect, useState, type ReactNode } from 'react';
import { api, Problem, problemText, type AddonName, type CatalogItem, type Checked, type Connections, type Detail, type EnvironmentSpec, type Session, type Template } from '../api.ts';
import { useLoad, useSettled } from '../live.ts';
import { go, Link } from '../router.tsx';
import { Creates, Diagram, Empty, Facts, Loading, Page, Trouble } from '../ui.tsx';
import { addonAbout, addonWords, componentError, lasting, newForm, newPart, seconds, suggestName, toSpec, type Form, type Part } from '../words.ts';

export function Provision({ template, session, connections }: { template: string; session: Session; connections?: Connections }) {
  const { data, error } = useLoad<CatalogItem[]>('catalog', ['template', 'connections']);
  const item = data?.find((i) => i.template.metadata.name === template);
  const gateway = connections?.status?.connections?.find((c) => c.name === 'public-urls');
  const open = !gateway || gateway.state === 'Connected';
  return (
    <Page title={item?.template.spec.title ?? template} lead={item?.template.spec.description} actions={<Link className="button" to="/">All templates</Link>}>
      <Trouble text={error} />
      {item?.missing && <p className="trouble">Not available now. {item.missing} <Link to="/connections">See the connections</Link></p>}
      {item && <Editor template={item.template} start={() => newForm(item.template, suggestName(item.template), undefined, open)} blocked={Boolean(item.missing)} limit={session.limit} />}
      {data && !item && <Empty><p>There is no template with this name.</p><Link to="/">Go to the catalog</Link></Empty>}
      {!data && !error && <Loading />}
    </Page>
  );
}

export function Customize({ name }: { name: string }) {
  const { data, error } = useLoad<Detail>(`environments/${name}`, []);
  return (
    <Page title={`Customize ${name}`} lead="Runway changes only what is different. Programs that change are restarted."
      actions={<Link className="button" to={`/environments/${name}`}>Back to {name}</Link>}>
      <Trouble text={error} />
      {data?.template && <Editor template={data.template} start={() => newForm(data.template as Template, name, data.environment.spec)} existing={name} />}
      {data && !data.template && <Empty><p>The template of this environment was deleted, so it cannot be changed.</p></Empty>}
      {!data && !error && <Loading />}
    </Page>
  );
}

type Answer = { for: string; ok?: Checked; message?: string; fields: Record<string, string> };

function Editor({ template, start, existing, blocked = false, limit }: { template: Template; start: () => Form; existing?: string; blocked?: boolean; limit?: number }) {
  const [form, setForm] = useState(start);
  const [answer, setAnswer] = useState<Answer>();
  const [busy, setBusy] = useState(false);
  const set = (change: Partial<Form>) => { setForm((old) => ({ ...old, ...change })); };

  const [method, path] = existing ? ['PUT', `environments/${existing}`] : ['POST', 'environments'];
  const spec = toSpec(template, form);
  // Compared as text, so that an equal request is not checked twice.
  const body = JSON.stringify({ name: form.name, spec });
  const settled = useSettled(body);
  const nameless = !form.name;

  useEffect(() => {
    const stop = new AbortController();
    const asked = JSON.parse(settled) as { name: string };
    // Without a name the rest is still worth checking.
    if (!asked.name) asked.name = 'your-name-here';
    api<Checked>(`${path}?dryRun=true`, method, asked, stop.signal).then(
      (ok) => { setAnswer(ok.problem ? { for: settled, message: ok.problem.message, fields: ok.problem.fields ?? {} } : { for: settled, ok, fields: {} }); },
      (e: unknown) => {
        if (!stop.signal.aborted) setAnswer({ for: settled, message: problemText(e), fields: {} });
      },
    );
    return () => { stop.abort(); };
  }, [settled, path, method]);

  const checked = answer?.for === body;
  const fields = answer?.fields ?? {};
  const submit = () => {
    setBusy(true);
    api<Checked>(path, method, JSON.parse(body)).then(
      (made) => { go(`/environments/${made.environment.metadata.name}`); },
      (e: unknown) => { setBusy(false); setAnswer({ for: body, message: problemText(e), fields: e instanceof Problem ? e.fields : {} }); },
    );
  };
  const { spec: t } = template;
  const included = (t.addons ?? []).filter((a) => a.always).map((a) => a.name);
  const optional = (t.addons ?? []).filter((a) => !a.always).map((a) => a.name);
  const addons = [...included, ...form.addons.filter((a) => !included.includes(a))];
  const size = t.sizes.find((s) => s.name === form.size);

  return (
    <form className="launch" onSubmit={(e) => { e.preventDefault(); submit(); }}>
      <div className="stack">
        <section className="panel">
          <h2>{existing ? 'Size and access' : 'Basics'}</h2>
          {!existing && (
            <div className="pair">
              <Field id="name" label="Name" hint="Part of its address. Letters, numbers and dashes." error={nameless ? 'Give it a name to go on.' : fields['metadata.name']}>
                {(a) => (
                  <span className="joined">
                    <input {...a} className="mono" value={form.name} required autoComplete="off" autoCapitalize="none" spellCheck={false} onChange={(e) => { set({ name: e.target.value }); }} />
                    <button type="button" onClick={() => { set({ name: suggestName(template) }); }}>Another</button>
                  </span>
                )}
              </Field>
              <Lifetime longest={t.maxTTL} form={form} set={set} error={fields['spec.ttl']} />
            </div>
          )}
          <fieldset aria-describedby={fields['spec.size'] ? 'size-wrong' : undefined}>
            <legend>Size</legend>
            <div className="choices">
              {t.sizes.map((s) => (
                <label key={s.name} className="choice">
                  <input type="radio" name="size" checked={form.size === s.name} onChange={() => { set({ size: s.name }); }} />
                  <span>{s.name}<span>{s.cpu} CPU, {s.memory} memory, up to {s.pods} pods</span></span>
                </label>
              ))}
            </div>
            <Wrong id="size" text={fields['spec.size']} />
          </fieldset>
          {t.allowPublicURL && (
            <div>
              <label className="choice">
                <input type="checkbox" checked={form.publicURL} onChange={(e) => { set({ publicURL: e.target.checked }); }} />
                <span>Public URL<span>Anybody with the address can open it. Without it, only programs in the environment can.</span></span>
              </label>
              <Wrong id="public" text={fields['spec.publicURL']} />
            </div>
          )}
        </section>

        {(included.length > 0 || optional.length > 0) && (
          <section className="panel">
            <h2>Databases and cloud services</h2>
            <p className="muted">Your programs get the address and login of each one as environment variables.</p>
            <div className="choices">
              {[...included, ...optional].map((a) => <AddonChoice key={a} name={a} always={included.includes(a)} form={form} set={set} />)}
            </div>
          </section>
        )}

        <Components template={template} form={form} set={set} spec={spec} fields={fields} open={existing !== undefined} />
      </div>

      <aside className="panel summary" aria-label="Summary">
        <h2>{existing ? 'After the change' : 'Ready to go'}</h2>
        <button className="primary wide" type="submit" disabled={busy || blocked || nameless || !checked || !answer.ok}>
          {busy ? 'Sending…' : existing ? 'Apply the changes' : 'Create it'}
        </button>
        <p role="status" className={checked && !answer.ok ? 'wrong' : 'muted small'}>
          {nameless ? 'Give it a name to go on.' : !checked ? 'Asking the cluster…' : answer.ok ? 'The cluster accepts this.' : answer.message}
        </p>
        {answer?.ok?.missing && <p className="warn">{answer.ok.missing} It would wait until that is back.</p>}
        {limit !== undefined && <p className="muted small">You can have {limit} environments at a time, and extend each one up to {lasting(t.maxLifetime)}.</p>}
        <Facts mono={false} of={{
          Name: !existing && <span className="mono">{form.name || '–'}</span>,
          Lives: !existing && (lasting(spec.ttl ?? '') || '–'),
          Size: size && `${size.name}: ${size.cpu} CPU, ${size.memory}`,
          Reachable: form.publicURL ? 'from a browser' : 'inside the cluster only',
        }} />
        <Diagram parts={form.components} addons={addons} publicURL={form.publicURL} />
        {answer?.ok && <details><summary>What Runway will create ({answer.ok.creates.length})</summary><Creates items={answer.ok.creates} /></details>}
        {answer?.ok && <details><summary>YAML, for kubectl apply</summary><pre tabIndex={0}>{answer.ok.yaml}</pre></details>}
      </aside>
    </form>
  );
}

function Lifetime({ longest, form, set, error }: { longest: string; form: Form; set: (f: Partial<Form>) => void; error?: string }) {
  const quick = [1, 4, 8, 24].filter((h) => h * 3600 <= seconds(longest));
  return (
    <Field id="amount" label="How long" hint={`At most ${lasting(longest)} now. You can extend it later.`} error={error}>
      {(a) => (
        <span className="lifetime">
          <span className="joined">
            <input {...a} type="number" min={1} required value={form.amount} onChange={(e) => { set({ amount: e.target.value }); }} />
            <select aria-label="Unit" value={form.unit} onChange={(e) => { set({ unit: e.target.value as Form['unit'] }); }}><option value="h">hours</option><option value="m">minutes</option></select>
          </span>
          {quick.map((h) => <button key={h} type="button" className="tag" aria-pressed={form.unit === 'h' && form.amount === String(h)} onClick={() => { set({ amount: String(h), unit: 'h' }); }}>{lasting(`${h}h`)}</button>)}
        </span>
      )}
    </Field>
  );
}

function AddonChoice({ name, always, form, set }: { name: AddonName; always: boolean; form: Form; set: (f: Partial<Form>) => void }) {
  const toggle = (on: boolean) => { set({ addons: on ? [...form.addons, name] : form.addons.filter((a) => a !== name) }); };
  return (
    <label className="choice">
      <input type="checkbox" disabled={always} checked={always || form.addons.includes(name)} onChange={(e) => { toggle(e.target.checked); }} />
      <span>{addonWords[name]}<span>{addonAbout[name]}{always && '. Always part of this template'}</span></span>
    </label>
  );
}

/** Things to start a custom environment from. Each one runs as it is. */
const starters: [string, Partial<Part>][] = [
  ['Web server', { name: 'web', image: 'nginx:1.29-alpine', port: '80' }],
  ['Redis cache', { name: 'cache', image: 'redis:8-alpine', port: '6379' }],
  ['Python', { name: 'app', image: 'python:3.13-alpine', port: '8080', command: 'python -m http.server 8080' }],
  ['Your own image', { name: 'app' }],
];
const most = 4;

function Components({ template, form, set, spec, fields, open }: {
  template: Template; form: Form; set: (f: Partial<Form>) => void; spec: EnvironmentSpec; fields: Record<string, string>; open: boolean;
}) {
  const own = template.spec.custom ?? false;
  const list = form.components;
  const change = (id: number, more: Partial<Part>) => { set({ components: list.map((one) => (one.id === id ? { ...one, ...more } : one)) }); };
  const add = (part: Partial<Part>) => {
    let name = part.name ?? 'app';
    for (let n = 2; list.some((c) => c.name === name); n++) name = `${part.name ?? 'app'}-${n}`;
    set({ components: [...list, newPart({ ...part, name })] });
  };
  return (
    <section className="panel">
      <h2>Programs</h2>
      <p className="muted">{own ? 'The first one gets the visitors. They reach each other by name.' : 'These work as they are. Open one to use your own image, run more copies or set variables.'}</p>
      {list.map((c, n) => {
        const wrong = (input: string) => componentError(fields, spec, c.name.trim(), input);
        const given = own ? [] : template.spec.components.find((one) => one.name === c.name)?.env ?? [];
        // An id has to stay the same while the name is typed.
        const id = own ? String(n) : c.name;
        const inputs = (
          <div className="stack">
            {own && (
              <div className="pair">
                <Field id={`part-${id}`} label="Program name" hint={c.name && c.port ? `The others find it at ${c.name}:${c.port}` : undefined} error={wrong('name')}>
                  {(a) => <input {...a} className="mono" required value={c.name} autoCapitalize="none" spellCheck={false} onChange={(e) => { change(c.id, { name: e.target.value }); }} />}
                </Field>
                <Field id={`port-${id}`} label="Port" hint="Where it listens" error={wrong('port')}>
                  {(a) => <input {...a} type="number" min={1} max={65535} required value={c.port} onChange={(e) => { change(c.id, { port: e.target.value }); }} />}
                </Field>
              </div>
            )}
            <div className="pair">
              <Field id={`image-${id}`} label="Image" hint={own ? 'For example ghcr.io/acme/api:1.4' : undefined} error={wrong('image')}>
                {(a) => <input {...a} className="mono" required={own} value={c.image} autoCapitalize="none" spellCheck={false} onChange={(e) => { change(c.id, { image: e.target.value }); }} />}
              </Field>
              <Field id={`replicas-${id}`} label="Replicas" hint={`Copies that run at once, up to ${template.spec.maxReplicas ?? 1}`} error={wrong('replicas')}>
                {(a) => <input {...a} type="number" min={1} value={c.replicas} onChange={(e) => { change(c.id, { replicas: e.target.value }); }} />}
              </Field>
            </div>
            {own && (
              <Field id={`command-${id}`} label="Command" hint="Leave it empty to run what the image starts by itself" error={wrong('command')}>
                {(a) => <input {...a} className="mono" value={c.command} autoCapitalize="none" spellCheck={false} onChange={(e) => { change(c.id, { command: e.target.value }); }} />}
              </Field>
            )}
            <Field id={`env-${id}`} label="Environment variables" error={wrong('env')}
              hint={`One NAME=value per line. Do not put secrets here: everybody can read them.${given.length ? ` The template sets ${given.map((v) => v.name).join(', ')}.` : ''}`}>
              {(a) => <textarea {...a} rows={own ? 2 : 3} value={c.env} onChange={(e) => { change(c.id, { env: e.target.value }); }} />}
            </Field>
          </div>
        );
        return own ? (
          <fieldset key={c.id} className="part">
            <legend className="part-title">{c.name || 'Unnamed'}</legend>
            {inputs}
            {list.length > 1 && <button type="button" className="quiet part-remove" aria-label={`Remove ${c.name}`} onClick={() => { set({ components: list.filter((one) => one.id !== c.id) }); }}>Remove</button>}
          </fieldset>
        ) : (
          <details key={c.id} className="part" open={open || undefined}>
            <summary><b>{c.name}</b> <span className="mono muted">{c.image}</span> <span className="muted">{c.replicas || '?'} running</span></summary>
            {inputs}
          </details>
        );
      })}
      {own && (list.length < most ? (
        <div className="pills" role="group" aria-label="Add a program">
          <span className="pills-label" aria-hidden="true">Add</span>
          {starters.map(([label, part]) => <button key={label} type="button" className="tag" onClick={() => { add(part); }}>+ {label}</button>)}
        </div>
      ) : <p className="muted small">An environment has at most {most} programs.</p>)}
    </section>
  );
}

type InputProps = { id: string; 'aria-invalid'?: true; 'aria-describedby': string };

function Field({ id, label, hint, error, children }: { id: string; label: string; hint?: string; error?: string; children: (props: InputProps) => ReactNode }) {
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {children({ id, 'aria-invalid': error ? true : undefined, 'aria-describedby': `${id}-hint ${id}-wrong` })}
      {hint && <p className="hint" id={`${id}-hint`}>{hint}</p>}
      <Wrong id={id} text={error} />
    </div>
  );
}

const Wrong = ({ id, text }: { id: string; text?: string }) => (text ? <p className="wrong" id={`${id}-wrong`}>{text}</p> : null);
