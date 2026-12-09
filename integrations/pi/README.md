# Pi context report

Pi computes its own context-window occupancy, so a saved session file alone
cannot say how full the window is. This extension reports that reading, the
current model, the thinking level, and the session file to a local herdr
instance.

The thinking level is reported because a saved session records it only per
completed response: a pane that has not answered yet has nothing to read, and the
composer's metadata line is where a person checks the depth before asking. Roost
normalises pi's `off`…`max` onto the same scale it reads from Codex, ACP and
Hermes, so the same depth is the same word whichever runtime reports it.

Install it beside herdr's own Pi integration:

```sh
cp roost-context.js ~/.pi/agent/extensions/roost-context.js
```

The extension does nothing unless it runs inside herdr (`HERDR_ENV=1`). It
reports on session start, model changes, turn end, compaction, and tree
navigation, and clears its tokens when the session shuts down. Roost accepts a
report only when the session file it names is the file herdr associates with
the pane, so a report left behind by `/new` or `/resume` cannot describe the
next conversation.
