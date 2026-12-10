import { useEffect, useState } from 'react';
import { ServerStatus, TandemServer } from '../../modules/tandem-server';

// The state of the servers running on the phone (standalone Android build).
// null where there are none to wait for: web, iOS and Expo Go use a backend
// on the laptop. Polling stops once they are ready: a later restart of one
// server is brief, and requests made meanwhile fail the usual way.
export function useLocalServer(): { status: ServerStatus | null; restart: () => void } {
  const [status, setStatus] = useState<ServerStatus | null>(() => TandemServer?.status() ?? null);

  useEffect(() => {
    if (!TandemServer || status?.stage === 'ready') return;
    const id = setInterval(() => {
      const next = TandemServer!.status();
      setStatus((prev) =>
        prev && prev.stage === next.stage && Math.abs(prev.progress - next.progress) < 0.01 && prev.message === next.message ? prev : next,
      );
    }, 400);
    return () => clearInterval(id);
  }, [status?.stage]);

  const restart = () => {
    TandemServer?.restart();
    setStatus(TandemServer?.status() ?? null);
  };
  return { status, restart };
}
