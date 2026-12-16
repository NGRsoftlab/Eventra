import { nextTick, onBeforeUnmount, onMounted, ref, type Ref } from "vue";

type AutoPageSizeOptions = {
  panel: Ref<HTMLElement | null>;
  scroll: Ref<HTMLElement | null>;
};

export function useAutoPageSize(options: AutoPageSizeOptions) {
  const pageSize = ref(12);
  let observer: ResizeObserver | null = null;
  let frame = 0;

  function measure() {
    window.cancelAnimationFrame(frame);
    frame = window.requestAnimationFrame(() => {
      const panel = options.panel.value;
      const scroll = options.scroll.value;
      if (!panel || !scroll) return;
      if (window.innerWidth <= 900) {
        pageSize.value = 8;
        return;
      }
      if (scroll.querySelector(".data-table-detail-row")) return;
      const headerHeight = scroll.querySelector("thead")?.getBoundingClientRect().height || 0;
      const row = scroll.querySelector("tbody tr:not(.data-table-detail-row):not(.data-table-empty-row)");
      const rowHeight = row?.getBoundingClientRect().height || 48;
      const available = scroll.clientHeight - headerHeight;
      if (available <= 0 || rowHeight <= 0) return;
      pageSize.value = Math.max(1, Math.floor((available + 1) / rowHeight));
    });
  }

  onMounted(() => {
    void nextTick(measure);
    if (typeof ResizeObserver !== "undefined") {
      observer = new ResizeObserver(measure);
      if (options.panel.value) observer.observe(options.panel.value);
      if (options.scroll.value) observer.observe(options.scroll.value);
    }
    window.addEventListener("resize", measure, { passive: true });
  });

  onBeforeUnmount(() => {
    observer?.disconnect();
    window.cancelAnimationFrame(frame);
    window.removeEventListener("resize", measure);
  });

  return { pageSize };
}
