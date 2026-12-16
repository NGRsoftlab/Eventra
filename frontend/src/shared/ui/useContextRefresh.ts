import { onBeforeUnmount, onMounted } from "vue";
import { registerContextRefresh } from "./context-menu";

export function useContextRefresh(refresh: () => void | Promise<void>) {
  let unregister: (() => boolean) | null = null;

  onMounted(() => {
    unregister = registerContextRefresh(refresh);
  });

  onBeforeUnmount(() => {
    unregister?.();
    unregister = null;
  });
}
