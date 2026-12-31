// The theme, set before the first paint: this script blocks the page.
// Without a choice of the reader, the page follows the system.
const theme = {
  key: "theme",
  system: matchMedia("(prefers-color-scheme: dark)"),
  chosen() {
    try {
      const value = localStorage.getItem(this.key);
      return value === "dark" || value === "light" ? value : "";
    } catch {
      return ""; // storage refused by the browser
    }
  },
  current() {
    return document.documentElement.dataset.theme || (this.system.matches ? "dark" : "light");
  },
  apply(value) {
    if (value) {
      document.documentElement.dataset.theme = value;
    } else {
      delete document.documentElement.dataset.theme;
    }
  },
  // toggle goes back to the system setting when it is the one asked for.
  toggle() {
    const next = this.current() === "dark" ? "light" : "dark";
    const value = next === (this.system.matches ? "dark" : "light") ? "" : next;
    this.apply(value);
    try {
      if (value) {
        localStorage.setItem(this.key, value);
      } else {
        localStorage.removeItem(this.key);
      }
    } catch {
      // The choice then lasts until the page is closed.
    }
  },
};
theme.apply(theme.chosen());
