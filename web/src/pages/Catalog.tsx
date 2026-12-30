import { useState } from 'react';
import type { CatalogItem, Connections } from '../api.ts';
import { useLoad } from '../live.ts';
import { Link } from '../router.tsx';
import { Creates, Diagram, Empty, Facts, Icon, Loading, Page, Trouble } from '../ui.tsx';
import { addonWords, connectionWords, lasting, needs } from '../words.ts';

const useCatalog = () => useLoad<CatalogItem[]>('catalog', ['template', 'connections']);
const titleOf = (i: CatalogItem) => i.template.spec.title ?? i.template.metadata.name;

export function Catalog({ connections }: { connections?: Connections }) {
  const { data, error } = useCatalog();
  const [search, setSearch] = useState('');
  const [tag, setTag] = useState('');
  const tags = [...new Set((data ?? []).flatMap((i) => i.template.spec.tags ?? []))].sort();
  const found = (data ?? []).filter(({ template: { metadata, spec } }) => {
    const text = [metadata.name, spec.title, spec.description, ...(spec.tags ?? [])].join(' ').toLowerCase();
    return (!tag || spec.tags?.includes(tag)) && search.toLowerCase().split(' ').every((word) => text.includes(word));
  });
  return (
    <Page title="What do you want to run?" lead="Each template builds a private environment of your own. You see every step, and it is removed when its time is up."
      command={['kubectl runway templates', 'kubectl get environmenttemplates']}>
      <Trouble text={error} />
      <div className="filters">
        <div className="field">
          <label htmlFor="search">Search</label>
          <input id="search" type="search" value={search} onChange={(e) => { setSearch(e.target.value); }} placeholder="database, queue, worker" />
        </div>
        <div className="tags" role="group" aria-label="Filter by tag">
          {tags.map((t) => <button key={t} type="button" className="tag" aria-pressed={t === tag} onClick={() => { setTag(t === tag ? '' : t); }}>{t}</button>)}
        </div>
      </div>
      {!data && !error && <Loading />}
      {data && found.length === 0 && (
        <Empty>{data.length ? <p>No template matches. Try another word or tag.</p> : <p>There are no templates yet. An admin adds them with <code>kubectl apply</code>.</p>}</Empty>
      )}
      <ul className="cards">{found.map((i) => <Card key={i.template.metadata.name} item={i} cloud={connections?.spec?.cloudBackend} />)}</ul>
    </Page>
  );
}

function Card({ item, cloud }: { item: CatalogItem; cloud?: string }) {
  const { metadata, spec } = item.template;
  const wanted = needs(item.template, cloud).filter((n) => n.always).map((n) => connectionWords[n.name]);
  return (
    <li className={item.missing ? 'card off' : 'card'}>
      <Icon name={spec.icon} />
      <h2><Link className="cover" to={`/templates/${metadata.name}`}>{titleOf(item)}</Link></h2>
      <p>{spec.description}</p>
      <div className="tags">{spec.tags?.map((t) => <span key={t} className="tag">{t}</span>)}</div>
      <Facts mono={false} of={{
        Sizes: spec.sizes.map((s) => s.name).join(', '),
        Lives: `up to ${lasting(spec.maxLifetime)}`,
        Needs: wanted.join(', ') || 'nothing extra',
      }} />
      {item.missing && <p className="warn">Not available now. {item.missing}</p>}
    </li>
  );
}

export function TemplatePage({ name, connections }: { name: string; connections?: Connections }) {
  const { data, error } = useCatalog();
  const item = data?.find((i) => i.template.metadata.name === name);
  if (!item) {
    return <Page title={name}><Trouble text={error} />{data ? <Empty><p>There is no template with this name.</p><Link to="/">Go to the catalog</Link></Empty> : <Loading />}</Page>;
  }
  const { spec } = item.template;
  const optional = needs(item.template, connections?.spec?.cloudBackend).filter((n) => !n.always).map((n) => connectionWords[n.name]);
  return (
    <Page title={titleOf(item)} lead={spec.description}
      actions={item.missing ? <button type="button" className="primary" disabled>Provision</button> : <Link className="button primary" to={`/templates/${name}/new`}>Provision</Link>}
      command={[`kubectl runway create NAME --template ${name} --ttl ${lasting(spec.maxTTL).replace(' ', '')}`, `kubectl get environmenttemplate ${name} -o yaml`]}>
      {item.missing && <p className="trouble">Not available now. {item.missing} <Link to="/connections">See the connections</Link></p>}
      <section className="panel"><h2>How it fits together</h2><Diagram t={item.template} /></section>
      <div className="split">
        <section className="panel">
          <h2>What Runway will create</h2>
          <p className="muted">With the default choices. NAME is the name you pick.</p>
          <Creates items={item.creates ?? []} />
        </section>
        <div className="stack">
          <section className="panel">
            <h2>Limits</h2>
            <table>
              <thead><tr><th>Size</th><th>CPU</th><th>Memory</th><th>Pods</th></tr></thead>
              <tbody>{spec.sizes.map((s) => <tr key={s.name}><td>{s.name}</td><td>{s.cpu}</td><td>{s.memory}</td><td>{s.pods}</td></tr>)}</tbody>
            </table>
            <Facts mono={false} of={{
              'At first': `up to ${lasting(spec.maxTTL)}`, 'With extensions': `up to ${lasting(spec.maxLifetime)}`,
              Replicas: `up to ${spec.maxReplicas ?? 1} per component`, 'Public URL': spec.allowPublicURL ? 'if you ask for it' : 'not allowed',
              'Add-ons': spec.addons?.map((a) => addonWords[a.name] + (a.always ? '' : ' (optional)')).join(', '), 'Options need': optional.join(', '),
            }} />
          </section>
          <details className="panel"><summary>YAML</summary><pre tabIndex={0}>{item.yaml}</pre></details>
        </div>
      </div>
    </Page>
  );
}
