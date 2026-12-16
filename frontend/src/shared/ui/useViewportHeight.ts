import { onBeforeUnmount, onMounted, ref } from "vue";

export function useViewportHeight() {
  const height = ref(typeof window === "undefined" ? 900 : window.innerHeight);

  function update() {
    height.value = window.innerHeight;
  }

  onMounted(() => {
    update();
    window.addEventListener("resize", update, { passive: true });
  });

  onBeforeUnmount(() => {
    window.removeEventListener("resize", update);
  });

  return height;
}
