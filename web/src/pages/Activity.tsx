import { useState } from 'react';
import type { Line } from '../api.ts';
import { useLoad, useSettled } from '../live.ts';
import { Empty, Entries, Loading, Page, Trouble } from '../ui.tsx';

const actions = ['Requested', 'Created', 'Changed', 'Ready', 'Edited', 'Extended', 'Repaired', 'Failed', 'Expired', 'Deleted', 'Closed'];
const nothing = { environment: '', user: '', action: '', from: '', to: '' };

export function Activity() {
  const [filter, setFilter] = useState(nothing);
  const set = (change: Partial<typeof nothing>) => { setFilter((old) => ({ ...old, ...change })); };
  const query = useSettled(new URLSearchParams(Object.entries(filter).filter(([, v]) => v)).toString(), 300);
  const { data, error } = useLoad<Line[]>(`activity?${query}`, ['record', 'connections']);
  const text = (id: 'environment' | 'user' | 'from' | 'to', label: string, type = 'search') => (
    <div className="field"><label htmlFor={id}>{label}</label><input id={id} type={type} value={filter[id]} onChange={(e) => { set({ [id]: e.target.value }); }} /></div>
  );
  return (
    <Page title="Activity" lead="Everything Runway did, for whom and why, across all environments. Open a line to see its settings and how long it took."
      actions={<><a className="button" href={`/api/activity?${query}&download=csv`}>Export CSV</a><a className="button" href={`/api/activity?${query}&download=json`}>Export JSON</a></>}
      command={['kubectl runway activity', 'kubectl get environmentrecords']}>
      <div className="panel filters">
        {text('environment', 'Environment')}
        {text('user', 'Who')}
        <div className="field">
          <label htmlFor="action">Action</label>
          <select id="action" value={filter.action} onChange={(e) => { set({ action: e.target.value }); }}>
            <option value="">All</option>{actions.map((a) => <option key={a}>{a}</option>)}
          </select>
        </div>
        {text('from', 'From day (UTC)', 'date')}
        {text('to', 'To day (UTC)', 'date')}
        <button type="button" onClick={() => { setFilter(nothing); }}>Clear</button>
      </div>
      <Trouble text={error} />
      {!data && !error && <Loading />}
      {data?.length === 0 && <Empty><p>Nothing matches. Clear the filters, or start an environment.</p></Empty>}
      {data && data.length > 0 && <section className="panel" aria-label="Entries"><Entries of={data} live /></section>}
    </Page>
  );
}
