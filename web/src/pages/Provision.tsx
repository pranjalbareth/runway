// One form for a new environment and for changing an existing one. While you
// type, the cluster checks the request with a server-side dry run: the same
// webhooks and policies as the real thing, so the form knows no rules itself.
import { useEffect, useState, type ReactNode } from 'react';
import { api, Problem, problemText, type AddonName, type CatalogItem, type Checked, type Detail, type Session, type Template } from '../api.ts';
import { useLoad, useSettled } from '../live.ts';
import { go, Link } from '../router.tsx';
import { Creates, Empty, Loading, Page, Trouble } from '../ui.tsx';
import { addonWords, componentError, lasting, newForm, toSpec, type Form } from '../words.ts';

export function Provision({ template, session }: { template: string; session: Session }) {
  const { data, error } = useLoad<CatalogItem[]>('catalog', ['template']);
  const item = data?.find((i) => i.template.metadata.name === template);
  const title = item ? `New ${item.template.spec.title ?? template}` : 'New environment';
  return (
    <Page title={title} lead={`Nothing is created until you press the button. You can have ${session.limit} environments at a time.`}>
      <Trouble text={error} />
      {item && <Editor template={item.template} start={newForm(item.template)} />}
      {data && !item && <Empty><p>There is no template called {template}.</p><Link to="/">Go to the catalog</Link></Empty>}
      {!data && !error && <Loading />}
    </Page>
  );
}

export function Customize({ name }: { name: string }) {
  const { data, error } = useLoad<Detail>(`environments/${name}`, []);
  return (
    <Page title={`Customize ${name}`} lead="Runway changes only what is different. Programs that change are restarted.">
      <Trouble text={error} />
      {data?.template && <Editor template={data.template} start={newForm(data.template, name, data.environment.spec)} existing={name} />}
      {data && !data.template && <Empty><p>The template of this environment was deleted, so it cannot be changed.</p></Empty>}
      {!data && !error && <Loading />}
    </Page>
  );
}

type Answer = { for: string; ok?: Checked; message?: string; fields: Record<string, string> };

function Editor({ template, start, existing }: { template: Template; start: Form; existing?: string }) {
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
  const commands = existing
    ? [`kubectl edit environment ${existing}`]
    : [`kubectl runway create ${form.name || 'NAME'} --template ${template.metadata.name} --ttl ${spec.ttl ?? ''} --size ${form.size}${form.publicURL ? ' --public-url' : ''}`];

  return (
    <form className="split" onSubmit={(e) => { e.preventDefault(); submit(); }}>
      <div className="stack">
        {!existing && (
          <div className="panel row">
            <Field id="name" label="Name" hint="Letters, numbers and dashes" error={nameless ? undefined : fields['metadata.name']}>
              {(a) => <input {...a} className="mono" value={form.name} required autoFocus autoComplete="off" autoCapitalize="none" placeholder="pr-1423" onChange={(e) => { set({ name: e.target.value }); }} />}
            </Field>
            <Field id="amount" label="How long" hint={`At most ${lasting(t.maxTTL)} now. You can extend it later.`} error={fields['spec.ttl']}>
              {(a) => (
                <span className="row">
                  <input {...a} type="number" min={1} required value={form.amount} onChange={(e) => { set({ amount: e.target.value }); }} />
                  <select aria-label="Unit" value={form.unit} onChange={(e) => { set({ unit: e.target.value as Form['unit'] }); }}><option value="h">hours</option><option value="m">minutes</option></select>
                </span>
              )}
            </Field>
          </div>
        )}
        <div className="panel">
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
          <fieldset>
            <legend>Options</legend>
            <div className="choices">
              {t.allowPublicURL && (
                <label className="choice">
                  <input type="checkbox" checked={form.publicURL} onChange={(e) => { set({ publicURL: e.target.checked }); }} />
                  <span>Public URL<span>Anybody with the address can open it. Without it, only programs in the environment can.</span></span>
                </label>
              )}
              {(t.addons ?? []).map((a) => <AddonChoice key={a.name} name={a.name} always={a.always ?? false} form={form} set={set} />)}
              {!t.allowPublicURL && !t.addons?.length && <p className="muted">This template has no options.</p>}
            </div>
            <Wrong id="public" text={fields['spec.publicURL']} />
          </fieldset>
        </div>
        {form.components.map((c, n) => {
          const change = (more: Partial<typeof c>) => { set({ components: form.components.map((one, i) => (i === n ? { ...one, ...more } : one)) }); };
          const wrong = (input: string) => componentError(fields, spec, c.name, input);
          const given = t.components[n]?.env ?? [];
          return (
            <details key={c.name} className="panel" open={existing !== undefined || undefined}>
              <summary><b>{c.name}</b> <span className="muted">{c.image}, {c.replicas || '?'} running</span></summary>
              <div className="stack">
                <div className="row">
                  <Field id={`image-${c.name}`} label="Image" error={wrong('image')}>
                    {(a) => <input {...a} className="mono" value={c.image} onChange={(e) => { change({ image: e.target.value }); }} />}
                  </Field>
                  <Field id={`replicas-${c.name}`} label="Replicas" hint={`Copies that run at once, up to ${t.maxReplicas ?? 1}`} error={wrong('replicas')}>
                    {(a) => <input {...a} type="number" min={1} value={c.replicas} onChange={(e) => { change({ replicas: e.target.value }); }} />}
                  </Field>
                </div>
                <Field id={`env-${c.name}`} label="Environment variables" error={wrong('env')}
                  hint={`One NAME=value per line. Do not put secrets here: everybody can read them.${given.length ? ` The template sets ${given.map((v) => v.name).join(', ')}.` : ''}`}>
                  {(a) => <textarea {...a} rows={3} value={c.env} onChange={(e) => { change({ env: e.target.value }); }} />}
                </Field>
              </div>
            </details>
          );
        })}
      </div>
      <section className="panel" aria-label="Check">
        <h2>{existing ? 'What it will consist of' : 'What Runway will create'}</h2>
        <p role="status" className={checked && !answer.ok ? 'wrong' : 'muted'}>
          {!checked ? 'Asking the cluster…' : answer.ok ? (nameless ? 'Give it a name to go on.' : 'The cluster accepts this.') : answer.message}
        </p>
        {answer?.ok?.missing && <p className="warn">{answer.ok.missing} It would wait until that is back.</p>}
        <button className="primary" type="submit" disabled={busy || nameless || !checked || !answer.ok}>
          {busy ? 'Sending…' : existing ? 'Apply the changes' : 'Create it'}
        </button>
        {answer?.ok && <Creates items={answer.ok.creates} />}
        {answer?.ok && <details><summary>YAML</summary><pre tabIndex={0}>{answer.ok.yaml}</pre></details>}
        <details><summary>The same with kubectl</summary><pre tabIndex={0}>{commands.join('\n')}</pre></details>
      </section>
    </form>
  );
}

function AddonChoice({ name, always, form, set }: { name: AddonName; always: boolean; form: Form; set: (f: Partial<Form>) => void }) {
  const toggle = (on: boolean) => { set({ addons: on ? [...form.addons, name] : form.addons.filter((a) => a !== name) }); };
  return (
    <label className="choice">
      <input type="checkbox" disabled={always} checked={always || form.addons.includes(name)} onChange={(e) => { toggle(e.target.checked); }} />
      <span>{addonWords[name]}<span>{always ? 'Always part of this template' : 'The programs get its address and login as variables'}</span></span>
    </label>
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
