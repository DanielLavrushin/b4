import {
  createContext,
  use,
  useCallback,
  useEffect,
  useMemo,
  useState,
} from "react";
import { apiPost } from "@api/apiClient";

const TOKEN_KEY = "b4_auth_token";

interface AuthContextType {
  token: string | null;
  isAuthenticated: boolean;
  isLoading: boolean;
  authRequired: boolean;
  hasSession: boolean;
  sessionLost: boolean;
  login: (username: string, password: string) => Promise<string | null>;
  logout: () => void;
}

const AuthContext = createContext<AuthContextType | null>(null);

export function AuthProvider({
  children,
  onLanguage,
}: Readonly<{
  children: React.ReactNode;
  onLanguage: (language: string) => void;
}>) {
  const [token, setToken] = useState<string | null>(() =>
    localStorage.getItem(TOKEN_KEY),
  );
  const [isLoading, setIsLoading] = useState(true);
  const [authRequired, setAuthRequired] = useState(false);
  const [isAuthenticated, setIsAuthenticated] = useState(false);
  const [sessionLost, setSessionLost] = useState(false);

  // Check auth status on mount
  useEffect(() => {
    const checkAuth = async () => {
      try {
        const headers: Record<string, string> = {};
        const savedToken = localStorage.getItem(TOKEN_KEY);
        if (savedToken) {
          headers["Authorization"] = `Bearer ${savedToken}`;
        }

        const r = await fetch("/api/auth/check", { headers });
        const data = (await r.json()) as {
          auth_required?: boolean;
          authenticated?: boolean;
          language?: string;
        };
        if (data.language) onLanguage(data.language);

        if (data.auth_required) {
          setAuthRequired(true);
          setIsAuthenticated(data.authenticated === true);
          if (!data.authenticated) {
            localStorage.removeItem(TOKEN_KEY);
            setToken(null);
          }
        } else {
          setAuthRequired(false);
          setIsAuthenticated(true);
        }
      } catch {
        // If check fails (server down etc.), fail closed
        setAuthRequired(true);
        setIsAuthenticated(false);
        localStorage.removeItem(TOKEN_KEY);
        setToken(null);
      } finally {
        setIsLoading(false);
      }
    };

    void checkAuth();
  }, [onLanguage]);

  const login = useCallback(
    async (username: string, password: string): Promise<string | null> => {
      try {
        const data = await apiPost<{ token: string }>("/api/auth/login", {
          username,
          password,
        });
        localStorage.setItem(TOKEN_KEY, data.token);
        setToken(data.token);
        setIsAuthenticated(true);
        setSessionLost(false);
        return null;
      } catch {
        return "Invalid username or password";
      }
    },
    [],
  );

  const logout = useCallback(() => {
    const savedToken = localStorage.getItem(TOKEN_KEY);
    if (savedToken) {
      fetch("/api/auth/logout", {
        method: "POST",
        headers: { Authorization: `Bearer ${savedToken}` },
      }).catch(() => {});
    }
    localStorage.removeItem(TOKEN_KEY);
    setToken(null);
    setIsAuthenticated(false);
    setSessionLost(false);
  }, []);

  const signedIn = authRequired && isAuthenticated;

  useEffect(() => {
    if (!signedIn || sessionLost) return;
    let active = true;
    const probe = () => {
      void checkSession().then((state) => {
        if (state === "rejected" && active) setSessionLost(true);
      });
    };
    sessionProbes.add(probe);
    return () => {
      active = false;
      sessionProbes.delete(probe);
    };
  }, [signedIn, sessionLost]);

  useEffect(() => {
    if (!sessionLost) return;
    let active = true;
    const recover = () => {
      void checkSession().then((state) => {
        if (state !== "confirmed" || !active) return;
        setToken(getAuthToken());
        setSessionLost(false);
      });
    };
    const unwatch = watchAuthToken(recover);
    recover();
    return () => {
      active = false;
      unwatch();
    };
  }, [sessionLost]);

  const hasSession =
    !isLoading && (!authRequired || (isAuthenticated && !sessionLost));

  const value = useMemo(
    () => ({
      token,
      isAuthenticated,
      isLoading,
      authRequired,
      hasSession,
      sessionLost,
      login,
      logout,
    }),
    [
      token,
      isAuthenticated,
      isLoading,
      authRequired,
      hasSession,
      sessionLost,
      login,
      logout,
    ],
  );

  return <AuthContext value={value}>{children}</AuthContext>;
}

export function useAuth(): AuthContextType {
  const context = use(AuthContext);
  if (!context) {
    throw new Error("useAuth must be used within AuthProvider");
  }
  return context;
}

export function getAuthToken(): string | null {
  return localStorage.getItem(TOKEN_KEY);
}

const sessionProbes = new Set<() => void>();

export function verifySession(): void {
  for (const probe of sessionProbes) probe();
}

function watchAuthToken(onChange: () => void): () => void {
  let last = getAuthToken();
  const handler = () => {
    const current = getAuthToken();
    if (current === last) return;
    last = current;
    onChange();
  };
  window.addEventListener("storage", handler);
  return () => window.removeEventListener("storage", handler);
}

type SessionState = "confirmed" | "rejected" | "unknown";

async function askSession(): Promise<SessionState> {
  for (;;) {
    const token = getAuthToken();
    const state = await askToken(token);
    if (getAuthToken() === token) return state;
  }
}

async function askToken(token: string | null): Promise<SessionState> {
  try {
    const headers: Record<string, string> = {};
    if (token) headers["Authorization"] = `Bearer ${token}`;
    const r = await fetch("/api/auth/check", { headers, cache: "no-store" });
    if (!r.ok) return "unknown";
    const data = (await r.json()) as {
      auth_required?: boolean;
      authenticated?: boolean;
    };
    if (data.auth_required === false || data.authenticated === true) {
      return "confirmed";
    }
    return data.auth_required === true ? "rejected" : "unknown";
  } catch {
    return "unknown";
  }
}

let sessionCheck: Promise<SessionState> | null = null;

function checkSession(): Promise<SessionState> {
  sessionCheck ??= askSession().finally(() => {
    sessionCheck = null;
  });
  return sessionCheck;
}
