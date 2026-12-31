import type { Environment, Session } from '../api.ts';
import { useLoad } from '../live.ts';
import { Link } from '../router.tsx';
import { Badge, Empty, Facts, Loading, Page, TimeLeft, Trouble } from '../ui.tsx';

export function Environments({ session }: { session: Session }) {
  const { data, error } = useLoad<Environment[]>('environments', ['environment']);
  return (
    <Page title="My environments" lead={data && `${data.length} of ${session.limit} in use.`} actions={<Link className="button primary" to="/">New environment</Link>}
      command={['kubectl runway list', 'kubectl get environments']}>
      <Trouble text={error} />
      {!data && !error && <Loading />}
      {data?.length === 0 && <Empty><p>You have no environment yet. Pick a template to start one.</p><Link className="button" to="/">Open the catalog</Link></Empty>}
      <ul className="cards">
        {data?.map((e) => {
          const ready = e.status?.conditions?.find((c) => c.type === 'Ready');
          return (
            <li key={e.metadata.name} className="card">
              <div className="card-title"><h2><Link className="cover" to={`/environments/${e.metadata.name}`}>{e.metadata.name}</Link></h2><Badge text={e.status?.phase ?? 'Pending'} /></div>
              <Facts mono={false} of={{ Template: e.spec.template, Size: e.spec.size, Time: <TimeLeft until={e.status?.expiresAt} />, Address: e.status?.externalURL }} />
              {ready?.status === 'False' && <p className="warn">{ready.message}</p>}
            </li>
          );
        })}
      </ul>
    </Page>
  );
}
