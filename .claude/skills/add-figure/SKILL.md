---
name: add-figure
description: Use when adding or changing a figure, bound, formula, proof, rate or citation in topology/ or docs/math/.
---

# Add or change a figure

A wrong figure looks like a right one. So each has a definition, a proof or a source, an independent test, and a place where a
measurement could refute it.

1. **Define it** on its page in `docs/math/`, with units, with what is left out, and with what makes it not exist.
   Name it as the field's papers and tools do. Use a word of our own only where there is none, and say that it is ours. Never
   give a figure the name of another one.
2. **Say where it is from.** Open the source and read the passage before you cite it, and put the section or theorem in the
   citation: `[Kim08, 3.1]`. If only the record was seen, cite without a section. Never cite from memory. Add the source to
   `docs/math/sources.md` with what is taken from it.
3. **Say what is ours.** A proof that is ours stands on the page in full. Look for the result in print first, and name what is
   close. If a source differs from us in a definition or a number, say how.
4. **Test it by something that was not made from it**: an oracle over all small cases, random networks held to the theorem, or a
   published number. See "How the figures are tested" in `docs/development.md`.
5. **Give two bounds, or an error, where it is not proved.** Never an estimate that looks exact.
6. **Add its row** to the table in `docs/math/figures.md`, with the function and the test, and to `docs/math/predictions.md` if it
   claims something about real networks.

Papers and books are cited, and never committed. Quote a sentence at most.

Done when `go test . ./topology/...` passes: `docs_test.go` holds the citations, functions and tests that the pages name to what
is there.
