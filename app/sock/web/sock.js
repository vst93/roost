// The sock package's JavaScript: what it declares, implemented on the web
// (sock.asuka.js, beside it, is what asuka native generate writes).
//
// A browser has no unix sockets, and roost's web build reaches a desktop through
// the hub instead (app/net/web). Answering "unsupported" is the honest shape:
// the caller says so on screen rather than retrying against nothing.

export function makeSocket() {
  return {
    call: async () => {
      throw new Error("unsupported");
    },
  };
}
