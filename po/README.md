# Translations

Murmel's user interface is written in English and translated with gettext.
Translations are welcome as pull requests.

## Files

| File | Purpose |
|------|---------|
| `murmel.pot` | Template with every translatable message, generated from the source |
| `<lang>.po` | One translation per language, e.g. `de.po`, `pt_BR.po` |
| `LINGUAS` | The languages that are built into the app |

## Adding a translation

1. Create the catalog from the template, e.g. for German:

   ```sh
   msginit -l de_DE.UTF-8 -i po/murmel.pot -o po/de.po
   ```

2. Translate the `msgstr` entries, with a text editor or a gettext editor
   such as Poedit or GNOME Translation Editor. Comments starting with `#.`
   explain short or ambiguous messages; some give a length guide, e.g.
   for notifications, which show on one line in the narrowest window. Keep
   placeholders like `%s` and `%d`; to change their order use `%[2]s` style
   indexes.
3. Add the language code (`de`) on its own line to `po/LINGUAS`.
4. Check it: `tools/install-translations.sh` must pass (it runs
   `msgfmt --check`, as CI does).
5. Open a pull request with `po/de.po` and `po/LINGUAS`.

## Testing a translation

Compile the translations into a scratch directory and point Murmel at it:

```sh
tools/install-translations.sh /tmp/murmel-locale
MURMEL_LOCALEDIR=/tmp/murmel-locale LANG=de_DE.UTF-8 go run -mod=vendor ./cmd/murmel
```

## Updating a translation

`tools/update-pot.sh` regenerates the template and merges it into every
`po/*.po`: new messages are added empty, changed ones keep their old
translation marked `fuzzy`, removed ones are kept at the end as `#~`.
Translate what is empty or `fuzzy` (and remove the `fuzzy` mark).
`tools/verify.sh` prints how many messages each language still lacks.

> [!NOTE]
> Until they are translated, empty and `fuzzy` messages show in English.

## For developers

- Wrap user-visible text in `i18n.Tr("…")`; a number that decides the
  grammar goes through `i18n.TrN("%d item", "%d items", n)`.
- Write whole sentences with placeholders instead of joining pieces, and
  put a `// TRANSLATORS: …` comment above messages that need context; for
  messages with little room (notifications, tab and page titles) the
  comment gives a length guide.
- Regenerate the template with `tools/update-pot.sh` (CI fails when it is
  out of date).
- Murmel loads translations from `share/locale` next to its `bin`
  directory, so any install prefix works; `MURMEL_LOCALEDIR` takes
  precedence.
