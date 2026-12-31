// The frame around every page: who is signed in, the navigation, and which
// page an address belongs to.
import { useEffect, useState } from 'react';
import { api, Problem, problemText, type Connections as State, type Session } from './api.ts';
import { connect, useIsLive, useLoad, whenSignedOut } from './live.ts';
import { Activity } from './pages/Activity.tsx';
import { Archive, Ended } from './pages/Archive.tsx';
import { Catalog, TemplatePage } from './pages/Catalog.tsx';
import { Connections } from './pages/Connections.tsx';
import { EnvironmentPage } from './pages/Environment.tsx';
import { Environments } from './pages/Environments.tsx';
import { Customize, Provision } from './pages/Provision.tsx';
import { Link, usePath } from './router.tsx';
import { Empty, Loading, Page, Trouble } from './ui.tsx';
import { offline } from './words.ts';

export function App() {
  // undefined: not known yet. null: nobody is signed in.
  const [session, setSession] = useState<Session | null>();
  const [trouble, setTrouble] = useState<string>();
  const [attempt, setAttempt] = useState(0);
  const again = () => { setAttempt((n) => n + 1); };

  useEffect(() => {
    whenSignedOut(() => { setSession(null); });
    api<Session | null>('session').then(
      (s) => { setSession(s); setTrouble(undefined); },
      (e: unknown) => { setTrouble(problemText(e)); },
    );
  }, [attempt]);

  if (session === undefined) {
    return <div className="signin">{trouble ? <><Trouble text={trouble} /><p><button type="button" onClick={again}>Try again</button></p></> : <Loading />}</div>;
  }
  return session ? <Frame session={session} onSignOut={() => { setSession(null); }} /> : <SignIn onDone={again} />;
}

function SignIn({ onDone }: { onDone: () => void }) {
  const [name, setName] = useState('');
  const [trouble, setTrouble] = useState<string>();
  const submit = () => {
    api('login', 'POST', { name }).then(onDone, (e: unknown) => {
      // Behind a sign-in proxy this address does not exist.
      setTrouble(e instanceof Problem && e.status === 405 ? 'Sign in with your organisation first, then reload this page.' : problemText(e));
    });
  };
  return (
    <main className="signin">
      <form onSubmit={(e) => { e.preventDefault(); submit(); }}>
        <div className="threshold" />
        <h1>Runway</h1>
        <p className="lead">Pick a template, get your own environment, and watch it being built. It is removed when its time is up.</p>
        <div className="field">
          <label htmlFor="who">Your name</label>
          <input id="who" value={name} onChange={(e) => { setName(e.target.value); }} autoComplete="username" autoCapitalize="none" autoFocus required aria-describedby="who-hint" />
          <p className="hint" id="who-hint">This is a demo sign-in without a password. Use it only on your own machine.</p>
        </div>
        <Trouble text={trouble} />
        <button className="primary" type="submit">Sign in</button>
      </form>
    </main>
  );
}

const pages: [string, string][] = [
  ['/', 'Catalog'], ['/environments', 'My environments'], ['/activity', 'Activity'], ['/archive', 'Archive'], ['/connections', 'Connections'],
];

function Frame({ session, onSignOut }: { session: Session; onSignOut: () => void }) {
  const path = usePath();
  useEffect(connect, []);
  const live = useIsLive();
  const connections = useLoad<State>('connections', ['connections']);
  const down = offline(connections.data);
  const here = (to: string) => (to === '/' ? path === '/' || path.startsWith('/templates/') : path.startsWith(to));
  const signOut = () => { api('logout', 'POST').then(onSignOut, onSignOut); };
  return (
    <>
      <a className="skip" href="#main">Skip to the page</a>
      <header className="top">
        <Link to="/" className="wordmark"><i aria-hidden="true" />Runway</Link>
        <nav aria-label="Pages">
          {pages.map(([to, name]) => (
            <Link key={to} to={to} aria-current={here(to) ? 'page' : undefined}>
              {name}{to === '/connections' && down.length > 0 && <span className="alarm">{down.length} offline</span>}
            </Link>
          ))}
        </nav>
        <div className="who">
          <span role="status"><i className={live ? 'dot on' : 'dot'} />{live ? 'Live' : 'Reconnecting'}</span>
          <span>{session.name}</span>
          {session.devLogin && <button type="button" className="quiet" onClick={signOut}>Sign out</button>}
        </div>
      </header>
      <Route path={path} session={session} connections={connections.data} />
    </>
  );
}

function Route({ path, session, connections }: { path: string; session: Session; connections?: State }) {
  const [first, name = '', rest] = path.split('/').slice(1).map(decodeURIComponent);
  switch (first) {
    case '': return <Catalog connections={connections} />;
    case 'templates': return rest === 'new' ? <Provision key={name} template={name} session={session} /> : <TemplatePage name={name} connections={connections} />;
    case 'environments':
      if (!name) return <Environments session={session} />;
      return rest === 'customize' ? <Customize key={name} name={name} /> : <EnvironmentPage key={name} name={name} session={session} />;
    case 'activity': return <Activity />;
    case 'archive': return name ? <Ended key={name} record={name} /> : <Archive />;
    case 'connections': return <Connections session={session} connections={connections} />;
    default: return <Page title="No such page"><Empty><p>Nothing lives at this address.</p><Link to="/">Go to the catalog</Link></Empty></Page>;
  }
}
