import { useState } from 'react';
import { api, problemText, type CatalogItem, type Connection, type Connections as State, type Session } from '../api.ts';
import { useLoad } from '../live.ts';
import { Link } from '../router.tsx';
import { Ago, Badge, Facts, Loading, Page, Sure, Trouble } from '../ui.tsx';
import { connectionWords, needs, person } from '../words.ts';

const about: Record<string, { what: string; fix: string; command: string }> = {
  kubernetes: { what: 'Runs every environment.', fix: 'Look at the nodes of the cluster.', command: 'kubectl get nodes' },
  'public-urls': { what: 'Gives environments an address for browsers.', fix: 'Install Envoy Gateway and the shared gateway. For a local cluster, run make dev-up.', command: 'kubectl -n runway-system get gateway runway' },
  crossplane: { what: 'Builds the add-ons: databases, buckets, queues, tables and topics.', fix: 'Install Crossplane, its functions and the AWS provider. For a local cluster, run make dev-up.', command: 'kubectl get providers,functions' },
  mockcloud: { what: 'Imitates AWS inside this cluster. It costs nothing, and it forgets everything when it restarts.', fix: 'Start it again. Runway then puts back what was lost.', command: 'kubectl -n mockcloud-system scale deployment mockcloud --replicas=1' },
  aws: { what: 'Real buckets, queues, tables and topics in an AWS account. They cost money.', fix: 'Run make cloud-aws with credentials for the account. docs/aws.md explains each step.', command: 'make cloud-aws' },
};
const many = (c: Connection) => Object.keys(c.details ?? {}).length > 4;
const stateWords: Record<Connection['state'], string> = { Connected: 'Connected', Offline: 'Offline', NotSetUp: 'Not set up' };

export function Connections({ session, connections }: { session: Session; connections?: State }) {
  const catalog = useLoad<CatalogItem[]>('catalog', ['template']);
  const cloud = connections?.spec?.cloudBackend ?? 'mockcloud';
  const usedBy = (name: string) => {
    if (name === 'kubernetes') return 'every template';
    const found = (catalog.data ?? []).flatMap(({ template }) => needs(template, name === 'aws' ? 'aws' : 'mockcloud').filter((n) => n.name === name));
    const always = found.filter((n) => n.always).length;
    return [always && `${always} templates`, found.length > always && `optional in ${found.length - always}`].filter(Boolean).join(', ');
  };
  const changes = [...(connections?.status?.changes ?? [])].reverse();
  return (
    <Page title="Connections" lead="What Runway builds with. Each one is checked by really using it, about three times a minute."
      command={['kubectl runway connections', 'kubectl get connections default -o yaml']}>
      {!connections && <Loading />}
      <ul className="cards">
        {connections?.status?.connections?.map((c) => {
          const words = about[c.name];
          return (
            <li key={c.name} className="card">
              <div className="card-title"><h2>{connectionWords[c.name] ?? c.name}</h2><Badge text={stateWords[c.state]} /></div>
              <p>{words?.what}</p>
              <Facts mono={false} of={{
                Now: c.message, ...(many(c) ? {} : c.details), 'Last checked': <Ago at={c.lastChecked} />, 'Last worked': c.lastWorked && <Ago at={c.lastWorked} />, 'Needed by': catalog.data && (usedBy(c.name) || 'no template'),
              }} />
              {many(c) && <details><summary>Installed packages</summary><Facts mono={false} of={c.details ?? {}} /></details>}
              {c.state !== 'Connected' && words && <div className="stack"><p><b>{c.state === 'Offline' ? 'How to fix it' : 'How to set it up'}</b><br />{words.fix}</p><pre tabIndex={0}>{words.command}</pre></div>}
            </li>
          );
        })}
      </ul>
      <section className="panel">
        <h2>Where new cloud resources go</h2>
        <CloudChoice cloud={cloud} admin={session.admin} />
        <p className="muted">Existing environments stay where they are.</p>
      </section>
      {changes.length > 0 && (
        <section className="panel">
          <h2>What changed</h2>
          <ul className="log">{changes.map((c, n) => <li key={n}><Ago at={c.time} /> {c.message}{c.user && ` (${person(c.user)})`}</li>)}</ul>
          <p><Link to="/activity">See it between everything else</Link></p>
        </section>
      )}
    </Page>
  );
}

const clouds: [string, string][] = [['mockcloud', 'MockCloud'], ['aws', 'AWS'], ['none', 'Nowhere']];

function CloudChoice({ cloud, admin }: { cloud: string; admin: boolean }) {
  const [trouble, setTrouble] = useState<string>();
  const [busy, setBusy] = useState(false);
  const choose = (cloudBackend: string) => {
    setBusy(true);
    setTrouble(undefined);
    api('connections', 'PUT', { cloudBackend }).catch((e: unknown) => { setTrouble(problemText(e)); }).finally(() => { setBusy(false); });
  };
  const now = clouds.find(([name]) => name === cloud)?.[1] ?? cloud;
  return (
    <>
      <p>Now: <b>{now}</b>{cloud === 'none' && '. Templates that need a bucket, queue, table or topic are switched off.'}</p>
      <Trouble text={trouble} />
      {admin ? (
        <div className="actions">
          {clouds.filter(([name]) => name !== cloud).map(([name, word]) => (name === 'aws'
            ? <Sure key={name} label="Use AWS" question="AWS costs money for what environments use. Use it for new environments?" yes="Yes, use AWS" busy={busy} onYes={() => { choose(name); }} />
            : <button key={name} type="button" disabled={busy} onClick={() => { choose(name); }}>{name === 'none' ? 'Switch the cloud off' : `Use ${word}`}</button>))}
        </div>
      ) : <p className="muted">Only an admin can change this.</p>}
    </>
  );
}
