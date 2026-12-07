import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";

const NotifyContext = createContext<(message: string) => void>(() => {});

const VISIBLE_MS = 6000;
/** --motion-slow: the toast fades out with its message still in it, then the message is cleared (KIN-161). */
const LEAVE_MS = 240;

/** One polite live region for success messages ("Project created."). Messages hide after a few seconds;
 *  repeating the same message re-announces it. */
export function NotifyProvider({ children }: { children: ReactNode }) {
  const [message, setMessage] = useState("");
  const [visible, setVisible] = useState(false);
  const timers = useRef<number[]>([]);

  const notify = useCallback((m: string) => {
    timers.current.forEach(clearTimeout);
    setMessage("");
    setVisible(false);
    timers.current = [
      window.setTimeout(() => {
        setMessage(m); // empty first, so screen readers announce repeats
        setVisible(true);
      }, 30),
      window.setTimeout(() => setVisible(false), VISIBLE_MS),
      window.setTimeout(() => setMessage(""), VISIBLE_MS + LEAVE_MS),
    ];
  }, []);

  useEffect(() => () => timers.current.forEach(clearTimeout), []);

  return (
    <NotifyContext.Provider value={notify}>
      {children}
      {/* <output> is the native polite status region (implicit role="status"). */}
      <output className="notice" data-visible={visible && message ? "true" : "false"}>
        {message}
      </output>
    </NotifyContext.Provider>
  );
}

export function useNotify() {
  return useContext(NotifyContext);
}
