import "@/zod";
import { renderConsole } from "@luminyra/console/console";
import { startTheme } from "@luminyra/console/theme-provider";
import { MutationCache, QueryClient } from "@tanstack/react-query";
import { toast } from "sonner";

import { productArt } from "./product-art";
import { App } from "@/app";
import { Raw } from "@/components/raw";
import { Reload } from "@/components/reload";
import { ready } from "@/i18n";
import { ApiError, isConflict } from "@/lib/api";
import "sonner/dist/styles.css";
import "@/styles.css";

declare module "@tanstack/react-query" {
  interface Register {
    // inline marks a mutation whose error its form or dialog shows.
    mutationMeta: { inline?: boolean };
  }
}

// The queries a change never touches: the configuration, who signed in,
// and the sign-in itself.
const keep = new Set(["config", "login", "me", "oidc-callback"]);

// Any successful change refreshes every list on screen; a change that
// fails says why in a toast, unless its form shows the error itself.
const queryClient: QueryClient = new QueryClient({
  defaultOptions: { queries: { staleTime: 10_000, retry: 1 } },
  mutationCache: new MutationCache({
    onSuccess: () => queryClient.invalidateQueries({ predicate: (q) => !keep.has(String(q.queryKey[0])) }),
    onError: (error, _variables, _context, mutation) => {
      if (!mutation.meta?.inline) toast.error(error.message, { description: error instanceof ApiError ? error.raw : undefined });
    },
  }),
});

startTheme("mast");
// The active language is loaded before the first render, so no raw keys
// show while its chunk arrives.
await ready;
renderConsole(<App />, { product: { name: "mast", ...productArt, errorAction: (error, done) => <>{error instanceof ApiError && error.raw && <Raw className="mt-1.5">{error.raw}</Raw>}{isConflict(error) && <Reload onDone={done} />}</> }, queryClient });
