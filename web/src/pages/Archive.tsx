import { useState } from 'react';
import { api, problemText, type EnvironmentRecord } from '../api.ts';
import { useLoad } from '../live.ts';
import { Link } from '../router.tsx';
import { Ago, asLines, Empty, Entries, Facts, Loading, Page, Trouble } from '../ui.tsx';
import { addonWords, cloudWords, person, spoken } from '../words.ts';

export function Archive() {
  const { data, error } = useLoad<EnvironmentRecord[]>('records', ['record']);
  const ended = data?.filter((r) => r.spec.ended).sort((a, b) => (b.spec.ended ?? '').localeCompare(a.spec.ended ?? ''));
  return (
    <Page title="Archive" lead="Environments that have ended. Their log, settings and container logs are kept for 30 days." command="kubectl runway archive">
      <Trouble text={error} />
      {!data && !error && <Loading />}
      {ended?.length === 0 && <Empty><p>Nothing has ended yet.</p></Empty>}
      {ended && ended.length > 0 && (
        <div className="panel scroll" tabIndex={0} role="region" aria-label="Ended environments">
          <table>
            <thead><tr><th>Name</th><th>Template</th><th>Owner</th><th>How it ended</th><th>When</th><th>Lived</th></tr></thead>
            <tbody>
              {ended.map(({ metadata, spec }) => (
                <tr key={metadata.name}>
                  <td><Link to={`/archive/${metadata.name}`}>{spec.environment}</Link></td><td>{spec.template}</td><td>{person(spec.owner)}</td>
                  <td>{how(spec)}</td><td><Ago at={spec.ended} /></td><td>{lived(spec)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Page>
  );
}

const how = (s: EnvironmentRecord['spec']) => (s.outcome === 'Expired' ? 'Its time ran out' : `Deleted by ${person(s.endedBy)}`);
const lived = (s: EnvironmentRecord['spec']) => spoken((Date.parse(s.ended ?? '') - Date.parse(s.created)) / 1000);

export function Ended({ record }: { record: string }) {
  const { data, error } = useLoad<EnvironmentRecord>(`records/${record}`, [`record/${record}`]);
  if (!data) return <Page title={record}>{error ? <Trouble text={error} /> : <Loading />}</Page>;
  const s = data.spec;
  const entries = [...(s.entries ?? [])].reverse();
  const asked = s.entries?.find((e) => e.action === 'Requested');
  return (
    <Page title={s.environment} lead={s.ended ? `${how(s)}. It lived ${lived(s)}.` : 'This one is still running.'} command={[`kubectl runway activity ${s.environment}`, `kubectl get environmentrecord ${record} -o yaml`]}>
      <div className="split">
        <section className="panel"><h2>Everything that happened</h2><Entries of={asLines(entries)} /></section>
        <div className="stack">
          <section className="panel">
            <h2>What it was</h2>
            <Facts mono={false} of={{
              Template: s.template, Owner: person(s.owner), Size: s.size, 'Public URL': s.publicURL ? 'yes' : 'no',
              'Add-ons': s.addons?.map((a) => `${addonWords[a.name]} on ${cloudWords[a.backend ?? ''] ?? 'unknown'}`).join(', '),
              Created: new Date(s.created).toLocaleString(), Ended: s.ended && new Date(s.ended).toLocaleString(),
            }} />
          </section>
          {asked?.config && <section className="panel"><h2>What was asked for</h2><Facts of={asked.config} /></section>}
          {s.logsSecret && <SavedLogs record={record} />}
        </div>
      </div>
    </Page>
  );
}

function SavedLogs({ record }: { record: string }) {
  const [logs, setLogs] = useState<Record<string, string>>();
  const [trouble, setTrouble] = useState<string>();
  const show = () => { api<Record<string, string>>(`records/${record}/logs`).then(setLogs, (e: unknown) => { setTrouble(problemText(e)); }); };
  return (
    <section className="panel">
      <h2>Saved container logs</h2>
      <Trouble text={trouble} />
      {logs && !Object.keys(logs).length && <p>No log could be saved. The entries above say why.</p>}
      {logs ? Object.entries(logs).map(([name, text]) => <div key={name}><h3>{name}</h3><pre tabIndex={0}>{text || 'It wrote nothing.'}</pre></div>)
        : <div><p className="muted">The last 200 lines of each component. Only the owner and admins can read them.</p><button type="button" onClick={show}>Show the logs</button></div>}
    </section>
  );
}
