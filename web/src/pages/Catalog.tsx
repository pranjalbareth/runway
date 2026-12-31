import { useState } from 'react';
import type { CatalogItem } from '../api.ts';
import { useLoad } from '../live.ts';
import { Link } from '../router.tsx';
import { Empty, Icon, Loading, Page, Trouble } from '../ui.tsx';
import { partsOf } from '../words.ts';

export function Catalog() {
  const { data, error } = useLoad<CatalogItem[]>('catalog', ['template', 'connections']);
  const [search, setSearch] = useState('');
  const [kind, setKind] = useState('');
  const [part, setPart] = useState('');
  const all = data ?? [];
  const custom = all.find((i) => i.template.spec.custom);
  const words = search.toLowerCase().split(' ');
  const matches = ({ template: { metadata, spec } }: CatalogItem) => {
    const text = [metadata.name, spec.title, spec.description, spec.category, ...(spec.tags ?? [])].join(' ').toLowerCase();
    return words.every((word) => text.includes(word));
  };
  const inKind = (i: CatalogItem, k: string) => !k || i.template.spec.category === k;
  const inPart = (i: CatalogItem, p: string) => !p || partsOf(i.template).includes(p);
  const kinds = [...new Set(all.filter((i) => !i.template.spec.custom).flatMap((i) => i.template.spec.category ?? []))].sort();
  const parts = [...new Set(all.flatMap((i) => partsOf(i.template)))].sort();
  // Your own comes first: it fits when nothing else does.
  const found = all.filter((i) => matches(i) && inKind(i, kind) && inPart(i, part)).sort((a, b) => Number(b.template.spec.custom ?? false) - Number(a.template.spec.custom ?? false));
  return (
    <Page title="What do you want to run?" lead="Pick what is closest to your problem. You get a private environment that is removed when its time is up."
      actions={custom && <Link className="button" to={`/templates/${custom.template.metadata.name}`}>Build your own</Link>}
      command={['kubectl runway templates', 'kubectl get environmenttemplates']}>
      <Trouble text={error} />
      <div className="finder">
        <div className="field">
          <label htmlFor="search">Search</label>
          <input id="search" type="search" value={search} onChange={(e) => { setSearch(e.target.value); }} placeholder="Try webhook, login, report or database" />
        </div>
        <Pills label="Kind" of={kinds} chosen={kind} onChoose={setKind} count={(k) => all.filter((i) => matches(i) && inPart(i, part) && inKind(i, k)).length} />
        <Pills label="Uses" of={parts} chosen={part} onChoose={setPart} count={(p) => all.filter((i) => matches(i) && inKind(i, kind) && inPart(i, p)).length} />
      </div>
      {!data && !error && <Loading />}
      {data && found.length === 0 && (
        <Empty>{data.length ? <p>No template matches. Try another word{custom && <>, or <Link to={`/templates/${custom.template.metadata.name}`}>build your own</Link></>}.</p> : <p>There are no templates yet. An admin adds them with <code>kubectl apply</code>.</p>}</Empty>
      )}
      <ul className="cards">{found.map((i) => <Card key={i.template.metadata.name} item={i} />)}</ul>
    </Page>
  );
}

function Pills({ label, of, chosen, onChoose, count }: { label: string; of: string[]; chosen: string; onChoose: (v: string) => void; count: (v: string) => number }) {
  if (of.length < 2) return null;
  return (
    <div className="pills" role="group" aria-label={label}>
      <span className="pills-label" aria-hidden="true">{label}</span>
      {['', ...of].map((v) => (
        <button key={v} type="button" className="tag" aria-pressed={v === chosen} onClick={() => { onChoose(v === chosen ? '' : v); }}>{v || 'All'} <span className="count">{count(v)}</span></button>
      ))}
    </div>
  );
}

function Card({ item }: { item: CatalogItem }) {
  const { metadata, spec } = item.template;
  const parts = spec.custom ? ['Any image', 'Any add-on'] : partsOf(item.template);
  return (
    <li className={`card${item.missing ? ' off' : ''}${spec.custom ? ' own' : ''}`}>
      <div className="card-head">
        <Icon name={spec.icon} />
        <div>
          <h2><Link className="cover" to={`/templates/${metadata.name}`}>{spec.title ?? metadata.name}</Link></h2>
          {spec.category && <p className="muted small">{spec.category}</p>}
        </div>
      </div>
      <p>{spec.description}</p>
      {item.missing && <p className="warn">Not available now. {item.missing}</p>}
      <div className="tags card-foot">{(parts.length ? parts : ['No cloud needed']).map((p) => <span key={p} className="tag">{p}</span>)}</div>
    </li>
  );
}
