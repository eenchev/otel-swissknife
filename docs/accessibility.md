# Accessibility and keyboard

The web UI follows WCAG 2.1 AA. You can use all of the UI with the keyboard only. Screen readers get a name for each control and a title for each page.

## Keys

The modifier key is **⌘** on a Mac. On Linux and Windows, it is **Ctrl**.

| Key | Where | What it does |
| --- | --- | --- |
| Tab, Shift+Tab | all pages | Moves the focus to the next or the previous control. |
| Enter (on **Skip to the content**) | first Tab stop | Moves the focus to the content, after the top bar and the sidebar. |
| ⌘K or Ctrl+K | all pages | Opens or closes the command palette. |
| ↑, ↓, Enter, Esc | command palette | Moves in the list, opens the entry, closes the palette. |
| Enter or Space | item list, request list, trace spans | Opens the row. |
| ↑, ↓ | item list, request list, trace spans | Moves the focus to the row above or below. |
| Enter or Space | "⋯" button, ⓘ button | Opens the menu or the help. |
| ↑, ↓, Home, End | "⋯" menu | Moves to the next, the previous, the first or the last action. |
| ↓, ↑, Home, End, Enter, Space | dropdown | Opens the list. |
| ↓, ↑, Home, End | open dropdown list | Moves to the next, the previous, the first or the last choice. Disabled choices are skipped. |
| Enter, Space, Tab | open dropdown list | Selects the choice and closes the list. |
| A letter | dropdown | Goes to the next choice that starts with the letters that you typed. |
| Esc | menu, help, dropdown list, palette | Closes it. The focus goes back to its button. |
| Esc | trace in the item detail | Goes back to the item. |
| Esc | item, request or agent detail | Closes the detail. It does nothing while the focus is in a text field. |
| Esc | sidebar on a narrow screen | Closes the sidebar. A tap outside it also closes it. |
| Esc | a dialog | Closes the dialog and cancels it. Enter does the main action. Tab stays in the dialog. |
| ←, → | handle of the detail pane | Makes the pane wider or narrower. |
| Shift+Alt+F | code editors | Formats the text. See [Code editors](code-editors.md). |

On a touch screen, the UI does not show the shortcut hints, because there is no keyboard.

Esc closes only the top item. For example, when a menu is open over the trace in the item detail, Esc closes the menu, and the trace stays open. The next Esc goes back to the item, and the next one closes the detail.

## Focus

- A blue ring shows the control that has the focus.
- The command palette is a modal dialog. Tab stays in the palette. When the palette closes, the focus goes back to the control that had it before.
- A "⋯" menu puts the focus on its first action. Tab closes the menu.
- After a menu action, the focus goes back to the "⋯" button.
- A dropdown keeps the focus on its button while the list is open. `aria-activedescendant` tells a screen reader which choice is active.

## Names and structure

- Each page has one `h1` heading for screen readers. The browser tab shows the same title, for example "Traces: Requests · OTEL SwissKnife".
- All other headings are `h2`: the card titles, the sidebar section title and the dialog titles. The heading levels thus do not skip a level. The class `lead` makes the main titles of a page larger.
- A table, a list or a map that can scroll sideways is a `region` with a name and `tabindex="0"` (`scrollRegion` in `web/src/components/ui.tsx`). Tab stops on it, and the arrow keys scroll it. This is necessary on a phone, where wide tables scroll.
- A box of the Data flow map is a `button`. Its SVG `title` gives its name and its tooltip, for example "cart: 853 items · 20.3/s".
- The sidebar and the signal chips are `nav` landmarks. The ⚙ button opens a menu (`role="menu"`) with the links of **Send a sample**, **Test a Collector**, **Pipeline**, **Agents** and **Settings**. The current page has `aria-current="page"`.
- Each input, dropdown and text area has a label or an `aria-label`.
- The dropdowns are not the native browser `select`. They use the app style on all browsers and on phones. Each one is a `button` with `role="combobox"` and a `listbox` of `option` items (the WAI-ARIA select-only combobox pattern). The list opens below its button, or above it when there is not sufficient space below. The code is in `web/src/components/select.tsx`.
- Help (ⓘ) buttons are not inside a `summary`, because a control inside a control is not clear to a screen reader.

## Contrast

`web/src/lib/contrast.test.ts` reads `web/src/style.css` and checks these values in the light theme, the dark theme and the auto dark theme:

- All text colors and code colors on all surfaces: 4.5:1 or more.
- The text of the status pills on their background: 4.5:1 or more.
- The text of the primary buttons (`--on-accent`) on the accent color: 4.5:1 or more.
- The focus ring on all surfaces: 3:1 or more.

The test also makes sure that the auto dark theme and the dark theme have the same colors.

## Check the UI

The unit tests check the focus helpers (`web/src/lib/focus.ts`), the row keys, the menus, the dropdowns and the palette. To do a full check in a browser:

1. Start the proxy with traffic, for example with `demo/config.yaml` and `otel-swissknife loadgen`.
2. Run [axe-core](https://github.com/dequelabs/axe-core) on each page, in the light theme and in the dark theme, at a desktop width (1440 px) and a phone width (390 px). Also run it with an item detail and an open dropdown.
3. Push Tab on each page. Make sure that each stop shows the focus ring.

The last review (before 0.1.0) ran axe-core 4 on 18 pages, the Agents page with an open agent, at 1440 px in the dark theme and at 390 px in the light theme. Earlier reviews also covered the item detail and an open dropdown in both themes. It found no problems, also no best-practice problems. A keyboard test of the dropdowns found no problems: ↓ opens, ↓ moves, Enter selects, Space opens, Esc closes, Tab goes to the next control.
