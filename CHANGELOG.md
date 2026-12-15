# Changelog

What changed in each version of Byline, in plain English.

## 1.4.1 (15 Dec 2026)

- A changed number or a dropped "not" stops a send. The send check compares every number and negation in the text going out with the text that passed the checks; an added greeting or signature still passes. Checks are tied to the conversation that ran them.
- A stopped send says why: when Claude Code is still running an older copy of Byline's helper after an update, or when the check ran outside this conversation, the message says so and what to do. `byline_status` warns about an older running helper too, and no longer hangs when it can't tell.
- 16 new general rules (W23 to W38), including pseudo-clefts ("What we need is..."), lead-in lines ending in a colon, semicolon punchlines, stock openers and vocabulary, validation openers, promises of the writer's time, coined labels used before they're defined, urgency with no date, and American spelling as the default. Code blocks are skipped.
- `/byline:byline fix` rewrites someone else's draft and lists what it kept and what it dropped.
- A team can keep its own rules file between the general rules and each person's own (`team_rules_path`, or the `BYLINE_TEAM_RULES` environment variable).
- Setup asks before it stops flagging a general phrase your messages use, and now does so after one use. A writer who spells British in two or more messages has the American-spelling rule switched off and gets a spelling line in the brief. Setup also counts colons and brackets in your messages; when there are none, the brief says to leave them out of a reply.
- Messages under about 50 words skip the separate plan step.
- A reply that lacks a figure says so inside the sentence that needs it, with who the sources say supplies it. When your messages never use a list, a reply's asks stay in prose. A sentence over 45 words in a reply or message gets advice, never a failed check.
- The fact and phrase checks read a reply up to your real sign-off, not the first line that starts with your name, and a label spelled the other way from its source (colour, color) isn't flagged.
- `byline-mcp inventory [--json]` lists every copy of Byline Claude Code has installed and whether your voice files exist. It changes nothing and shows no file contents.

## 1.1.0 (1 Dec 2026)

- Byline writes a short plan first and checks it before drafting, then drafts into a file and runs one combined check (phrases, facts and structure) on it. The voice check runs only when you ask.
- Replies lead with what the reader needs first, give the reader's decision its own sentence right after, and number two or more asks with who and by when.
- Every question or request in the message being answered gets an answer, and the check makes sure.
- A settled answer is stated plainly; a status is dated to its source; a figure keeps the source's words for what it counts.
- The fact check flags an unbacked cause or absolute claim, a name joined to a fact no source joins it to, and an open item written as decided. Whole numbers are matched as numbers.
- A cut name stays cut, and chat replies end on a finished sentence.
- Byline keeps a copy of what you type in each conversation in `~/.byline/state/`, so the combined check can read your own request. It stays on your machine, and a copy more than a week old is deleted when a new conversation starts.

## 1.0.5 (18 Nov 2026)

- A post to a bot chat you've exempted goes through without an ask, even when Byline can't see its text.
- A mail tool you add whose name ends in `email_draft` gets draft handling: reading or deleting a draft stays silent, and sending a saved draft as it is gets its own ask.
- `/byline update` works as well as `/byline:byline update`; neither is mistaken for a request to write a message.
- When there's nothing newer, `/byline:byline update` now says you're already on the newest version.
- Behind the scenes: more of Byline's code is shared with its main source.

## 1.0.4 (18 Nov 2026)

- Docs no longer talk about usage tracking. Byline never had any; the wording just said so, and it's gone now.

## 1.0.3 (18 Nov 2026)

- You can now type `/byline:byline update` to update Byline itself. It says the version you're on, runs the update, and tells you to restart Claude Code.
- Byline's own commands — `/byline:byline update`, `setup`, `flag`, `check` and `review` — are no longer mistaken for a request to write a message.

## 1.0.2 (18 Nov 2026)

- Setup now starts on your very first message, whatever it says, instead of waiting for you to ask for a draft or tell Claude to set it up. You still get asked, and get to say no.
- The session-start message no longer tells you to ask Claude to set up Byline; it just says setup will start with your first message (or, if files are missing, that something needs fixing).
- Setup won't save a voice profile built from fewer than 1,000 words of your own writing unless you've said it's fine to go ahead with less, which Byline asks about by name (so a new hire without that much writing yet can still get set up).
- Setup now skips any message of yours that reads like it was drafted by an assistant (a status report with headings or bullet lists, or one that trips 2 or more of the general rules at once), so a sample like that can no longer switch off the rules meant to catch AI writing. It also only switches a general phrase off once your own messages use it in 2 different places, not just 1.

## 1.0.0 (12 Nov 2026)

- First public release. Byline writes email and Slack messages in your own voice, checks each one before it goes out, and turns phrases you flag into rules.
