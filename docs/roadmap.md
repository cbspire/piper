# Roadmap

Nothing on this page is implemented.

- **Batch:** many pairs of URLs from a file, with one combined report.
- **Crawling:** discover the pages of a site and pair them with the other site by path.
- **Scheduling:** repeat a comparison and report what changed since the last one.
- **Approval:** accept a difference so that later comparisons do not report it again.
- **Optional AI:** wording and grouping of findings behind a Go interface with no default implementation. It would be off unless configured, ask for explicit consent before any page content leaves the machine, and never decide whether pixels differ or whether a fix works. Piper must stay complete without it.
