// Package chat renders the conversation view: the channel chat and private
// conversations, fed by bus TextMessage events, and a multi-line composer
// that sends through the connection's Sender.
//
// Mumble messages may carry arbitrary HTML. Security model: a message is
// shown through richtext, which turns only a known subset into Pango markup
// it builds itself (richtext.Parse; text is escaped, so the sender's own
// markup never reaches Pango):
//   - links survive only with the schemes richtext opens (richtext.schemes:
//     http, https, mailto and mumble directly, steam after a question that
//     shows the whole link); others are dropped and leave their text.
//     Addresses written as text become links. A click goes through
//     richtext.openLink, which also asks first when a link's text is
//     another address than its target; the tooltip shows the target;
//   - images are shown only from data:image URIs (richtext.decodeDataURI,
//     at most 4 MiB decoded); a remote image is never fetched: a
//     stand-in says so and opens it in the browser on a click if it is on
//     http or https (builder.standIn);
//   - an embedded image is decoded only if its header names PNG, JPEG, GIF
//     or WebP of at most 2048×2048 pixels (richtext.CheckImage, before
//     gdk decodes it), and at most 8 per message (richtext.Build);
//     shown at most as wide as the row; a click (or Enter) opens it over
//     the whole window (richtext.openLightbox), where it can be saved as
//     received;
//   - should Pango reject the markup anyway, the paragraph is shown as
//     plain text (richtext.paragraph).
//
// Rows without HTML (log lines, errors) set their text with SetText; the
// plain text of a message (richtext.PlainText) is kept with its row.
//
// History is session-only with a bounded scrollback (maxRows); the view
// auto-scrolls to the newest row while the user is anchored at the bottom
// and shows a new-message indicator while they scrolled up.
package chat
