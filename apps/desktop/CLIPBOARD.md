# Automatic text forwarding

Off by default and after every restart. Select a paired peer, open **Automatic
clipboard forwarding**, and explicitly start it. The focused, visible window
checks for new UTF-8 clipboard text, up to 4 KiB, and queues it to that peer's
ordinary inbox, where normal transfer retention rules apply. The recipient's
clipboard permission still applies. An identity change cannot silently retarget
the send. Stop forwarding from the persistent indicator; previously queued
items can still be cancelled from the queue. The initial clipboard value,
recent duplicates, and text copied through this app are not forwarded.

This is one-way, plain-text forwarding, not silent remote clipboard replacement
or clipboard pull. The desktop watcher keeps no payload history and pauses
reading when the window loses focus. Wails only supplies text here; the watcher
cannot see source-app metadata or OS sensitivity flags. Recognizable PEM
private-key headers are excluded, but this is not secret detection. Turn
forwarding off before copying any sensitive text. Android is unchanged.
