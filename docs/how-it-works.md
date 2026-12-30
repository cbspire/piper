# How it works

Piper is visual first and DOM assisted. Pixels decide what is different; the DOM is read only to explain a difference that was seen. Every step is deterministic code. No AI is used and nothing is sent to a third party.

1. **Capture.** Both URLs open in isolated contexts of one Chromium process with the same viewport, pixel ratio, colour scheme and locale. Piper waits for the page, scrolls through it to trigger lazy loading, and takes a full-page screenshot and a snapshot of the DOM. Areas that change between two captures are ignored and reported.
2. **Align.** Rows of the two screenshots are paired in vertical bands, so a banner that is 20 px taller does not make everything below it different. A band can exist on one side only.
3. **Compare.** Aligned pixels are compared with a perceptual colour distance. Anti-aliased pixels are left out unless you ask for them. Changed pixels are clustered in regions. With no regions the comparison ends here.
4. **Locate.** Each region is mapped to elements on both sides with bounding boxes, paint order and browser hit-testing.
5. **Match.** Elements inside the regions, their relevant ancestors and nearby context are paired by meaning: text, role, accessible name, attributes, position. The rest of the page is not matched.
6. **Explain.** Geometry and computed styles of those pairs are compared. Displacement is attributed to the ancestor or sibling that causes it; consequences and repetitions are folded into one finding. The matched CSS rules are then read for the elements held responsible.
7. **Verify.** Each proposed fix is injected in the open target session, the page is captured and compared again, and the fix is removed. Only this step can make a cause *confirmed*. Your site is never modified.

The modules behind these steps are in [architecture.md](architecture.md).

## Limits

- A comparison is one page, one viewport and one moment. Personalised content, experiments, adverts and animations are differences unless you ignore them.
- Alignment is vertical only. Content that moved sideways, or blocks in a different order, is reported as changed, missing or extra.
- Two pages with little in common produce many missing and extra elements and few useful fixes.
- A verified fix means that fewer pixels differ at this viewport. It does not mean that the CSS is the best place to make the change, or that other pages and widths are unaffected.
- Different HTML that looks the same is only an implementation note, and only inside the areas that were investigated.
- Fonts, Chromium version and operating system change the pixels. Both sides of one comparison share them; compare reports from different machines with care.
- Canvas, video and cross-origin frames are compared as pixels but cannot be explained by CSS.
- Sites with bot protection can answer with a challenge page. Piper warns when it recognises one and does not try to bypass it.
- States that need interaction, such as an open menu or a hover, are not captured.
