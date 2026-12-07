# Pi context report

Pi computes its own context-window occupancy, so a saved session file alone
cannot say how full the window is. This extension reports that reading, the
current model, and the session file to a local herdr instance.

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
