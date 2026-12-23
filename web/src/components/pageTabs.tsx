// The tab rows on top of a page.
import type { JSX, RefObject } from "preact";
import { useEffect, useRef } from "preact/hooks";

/** showActive scrolls a sideways-scrolling row to center its active link. */
export function showActive(row: HTMLElement | null): void {
  const a = row?.querySelector<HTMLElement>('a[aria-current="page"]');
  if (!row || !a || row.scrollWidth <= row.clientWidth) {
    return;
  }
  row.scrollLeft = a.offsetLeft - row.offsetLeft - (row.clientWidth - a.offsetWidth) / 2;
}

/** useActiveInView gives the ref of a tab row. When key changes, the row shows its active tab. */
export function useActiveInView(key: string): RefObject<HTMLElement | null> {
  const row = useRef<HTMLElement>(null);
  useEffect(() => {
    showActive(row.current);
  }, [key]);
  return row;
}

/** PageName is the name of a page of the cog menu, at the start of its tab row. */
export function PageName({ children }: { children: string }): JSX.Element {
  return (
    <span class="tab-group page-name" aria-hidden="true">
      {children}
    </span>
  );
}

/** PageTabs is the row of tabs of a page. Each tab is [key, label, link]. */
export function PageTabs(props: {
  label: string;
  value: string;
  tabs: (readonly [string, string, string])[];
  title?: string; // the name of a page that no top tab names
}): JSX.Element {
  return (
    <nav class="page-tabs" aria-label={props.label} ref={useActiveInView(props.value)}>
      {props.title && <PageName>{props.title}</PageName>}
      {props.tabs.map(([key, label, href]) => (
        <a key={key} href={href} aria-current={key === props.value ? "page" : undefined}>
          {label}
        </a>
      ))}
    </nav>
  );
}
