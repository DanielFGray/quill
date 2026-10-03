// The playground's palette, in one place.
//
// A theme is a flavour plus the page's roles, so `app.css` can name a role (`var(--panel)`)
// instead of a colour and the editors can never drift away from the chrome around them. Adding
// or replacing a theme is one entry in `themes`; nothing else in the app changes.
import { catppuccinLatte, catppuccinMocha } from "@catppuccin/codemirror";
import type { CatppuccinColors } from "@catppuccin/palette";
import { flavors } from "@catppuccin/palette";
import { createEffect, createSignal, type Accessor } from "solid-js";
import type { Extension } from "@codemirror/state";

/** The page's colours, as the custom properties `app.css` paints with. */
export interface Roles {
  /** Behind the panes. */
  readonly "--bg": string;
  /** A pane, and an editor inside one: the same step, so the two have no seam. */
  readonly "--panel": string;
  readonly "--ink": string;
  readonly "--muted": string;
  /** Hairlines and borders. */
  readonly "--line": string;
  /** Anything the reader can act on: links, the active tab, the trace marker. */
  readonly "--accent": string;
  readonly "--error": string;
  /** A call that returned. */
  readonly "--ok": string;
  /** A call the runtime cut short. */
  readonly "--cut": string;
}

const roles = (colors: CatppuccinColors): Roles => ({
  "--bg": colors.mantle.hex,
  "--panel": colors.base.hex,
  "--ink": colors.text.hex,
  // `subtext1`, not `overlay2`: the muted roles carry real text, and `subtext1` is the last step
  // that clears WCAG AA on `base` in every flavour.
  "--muted": colors.subtext1.hex,
  "--line": colors.surface0.hex,
  "--accent": colors.blue.hex,
  "--error": colors.red.hex,
  "--ok": colors.green.hex,
  "--cut": colors.yellow.hex,
});

/** An editor theme, and the page it belongs to. */
export interface Theme {
  readonly name: string;
  /** Drives `color-scheme`, so form controls and scrollbars match. */
  readonly dark: boolean;
  readonly editor: Extension;
  readonly roles: Roles;
}

/**
 * Mocha over the other dark flavours because it has the most headroom: its weakest token colour
 * is a comment at 5.8:1 on its own background, where Frappe's comment sits at 4.5:1. Add a
 * flavour by adding an entry; `frappe` and `macchiato` are one line each.
 */
export const themes = {
  latte: {
    name: "Latte",
    dark: false,
    editor: catppuccinLatte,
    roles: roles(flavors.latte.colors),
  },
  mocha: { name: "Mocha", dark: true, editor: catppuccinMocha, roles: roles(flavors.mocha.colors) },
} as const satisfies Record<string, Theme>;

export type ThemeName = keyof typeof themes;

/**
 * The OS scheme, as a signal, because `MediaQueryList` is not one: an effect that only ever read
 * `matchMedia().matches` would not re-run when the OS scheme changed.
 */
const scheme = matchMedia("(prefers-color-scheme: dark)");
const [schemeDark, setSchemeDark] = createSignal(scheme.matches);
scheme.addEventListener("change", (event) => setSchemeDark(event.matches));

/** A theme the reader chose, which outranks the OS scheme until it is cleared. */
const [pinned, setPinned] = createSignal<ThemeName | undefined>(undefined);

/** The theme in force: the pinned one, else the OS scheme's. */
export const activeTheme: Accessor<Theme> = () =>
  themes[pinned() ?? (schemeDark() ? "mocha" : "latte")];

/**
 * Pins a theme, which is all a picker needs. Pass `undefined` to hand the choice back to the OS.
 */
export const selectTheme = setPinned;

/**
 * Paints the active theme onto the document and keeps it painted.
 *
 * `app.css` declares no colours, so this is what gives `var(--panel)` its value; the app root
 * calls it once. Editors read `activeTheme` themselves, which is what keeps them on the same
 * theme as the page.
 */
export function useTheme(): void {
  createEffect(activeTheme, (theme) => {
    const root = document.documentElement;
    for (const [role, value] of Object.entries(theme.roles)) root.style.setProperty(role, value);
    root.style.colorScheme = theme.dark ? "dark" : "light";
  });
}
