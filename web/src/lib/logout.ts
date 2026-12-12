import { createContext } from "svelte";

export const [getLogoutContext, setLogoutContext] = createContext<{
  confirm: () => Promise<void>;
  isLeaving: () => boolean;
  registerGuard: (guard: () => boolean) => () => void;
}>();
