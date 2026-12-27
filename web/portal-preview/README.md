# Central Portal: offline presentation preview

Open `index.html` locally in a modern browser. The page is deliberately separate from the production application and uses fixed synthetic records only. It doesn't read the system, connect to any host, take action on any native session, or implement authentication. All observer controls are disabled. The existing build/launch and web routes are unchanged.

Desktop cards, a narrow mobile layout, four display states, agent labels, search, state filtering and three subdued palettes are included. This is a design prototype; it does not replace PR29's Go offline state model or demonstrate an end-to-end live directory.

From `web`, run `npm run test:e2e -- e2e/portal-preview.spec.ts` with the installed Playwright browser. Tests use local files only and assert no network requests, disabled controls, theme selection, search, filtering, empty results and 390px viewport fit. A physical iPhone/browser test is not implied.
