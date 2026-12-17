// The page menu of the top bar: one button that opens all pages in groups.
// It replaces a long row of tabs. It closes on a choice, on Escape and on a
// click outside it.

import type { JSX } from "preact";

import { usePopover } from "./popover";

export interface NavGroup {
  title: string;
  pages: [string, string][];
}

/** The name of a page in the menu, or a fallback for pages not in it. */
export function pageTitle(groups: NavGroup[], page: string): string {
  for (const g of groups) {
    const p = g.pages.find(([k]) => k === page);
    if (p) {
      return p[1];
    }
  }
  return page.charAt(0).toUpperCase() + page.slice(1);
}

export function NavMenu(props: { groups: NavGroup[]; page: string }): JSX.Element {
  const { groups, page } = props;
  const [open, setOpen, root] = usePopover<HTMLDivElement>();
  return (
    <div class="nav-menu" ref={root}>
      <button
        class="nav-toggle"
        aria-expanded={open}
        aria-controls="nav-pages"
        aria-label="Pages"
        onClick={() => {
          setOpen(!open);
        }}
      >
        <span class="burger" aria-hidden="true">
          ☰
        </span>
        {pageTitle(groups, page)}
      </button>
      <nav id="nav-pages" class="nav-pages" hidden={!open}>
        {groups.map((g) => (
          <div class="nav-group" key={g.title}>
            <h4>{g.title}</h4>
            {g.pages.map(([k, l]) => (
              <a
                key={k}
                href={"#/" + k}
                class={page === k ? "active" : ""}
                aria-current={page === k ? "page" : undefined}
                onClick={() => {
                  setOpen(false);
                }}
              >
                {l}
              </a>
            ))}
          </div>
        ))}
      </nav>
    </div>
  );
}
