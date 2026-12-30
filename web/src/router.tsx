// Addresses, in a few lines. The server answers every unknown address with
// this page, so a link to an environment can be shared and reloaded.
import { useSyncExternalStore, type AnchorHTMLAttributes, type MouseEvent } from 'react';

const listeners = new Set<() => void>();
const tellAll = () => { listeners.forEach((tell) => { tell(); }); };
window.addEventListener('popstate', tellAll);

export const usePath = () => useSyncExternalStore((tell) => { listeners.add(tell); return () => listeners.delete(tell); }, () => window.location.pathname);

export function go(to: string) {
  window.history.pushState(null, '', to);
  window.scrollTo(0, 0);
  tellAll();
}

/** A normal link that does not reload the page. New tabs still work. */
export function Link({ to, ...rest }: { to: string } & AnchorHTMLAttributes<HTMLAnchorElement>) {
  const click = (e: MouseEvent) => {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    go(to);
  };
  return <a href={to} onClick={click} {...rest} />;
}
