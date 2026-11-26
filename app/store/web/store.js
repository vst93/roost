// The store package on the web: the same document, in this browser.
//
// A page has no ~/.config/roost/settings.json, so the three answers differ from
// the desktop's in exactly the places the window already handles:
//
//  * path() is "" — there is no file to name in the About group, and the 401
//    fix (`cat …/token`) is a command nobody could run from a browser, so
//    config.tokenCommand() returns "" and the settings page prints the state
//    without offering a fix that cannot work (docs/M172-R3.md's rule).
//  * save() throws when the browser refuses the write (storage disabled, a
//    quota, a private window). The settings page prints the reason instead of
//    claiming "Saved" — the same rule the desktop's 0600 write follows.
//  * the token is as private as the browser's own storage: readable by any
//    script on this origin. That is what localStorage is, and the settings
//    page's explanation line says where the document lives on this build.
//
// The key is namespaced so two roost builds on one origin do not overwrite each
// other's document, and so a person can find and delete it.

const KEY = "roost.settings";

export function makeStore() {
  return {
    load() {
      const value = window.localStorage.getItem(KEY);
      if (value === "") throw new Error("settings.json: empty document");
      return value ?? "";
    },
    path() {
      return "";
    },
    save(text) {
      try {
        window.localStorage.setItem(KEY, text);
      } catch (e) {
        // A full quota, a disabled store, a private window: the page must say
        // so rather than show a Saved line that is not true.
        throw new Error(e?.name === "QuotaExceededError" ? "quota_exceeded" : "storage_refused");
      }
    },
  };
}
