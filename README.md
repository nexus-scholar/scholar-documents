# Scholar Documents

Go project for scientific PDF inspection, structured extraction and evidence linked to source pages.

**Status** — DOC-A1 authorized for development. No production release. Module path `github.com/nexus-scholar/scholar-documents`.

[IDR-0001 — PDF foundation and delivery plan](docs/IDR-0001-pdf-foundation.md) records the selected direction for Windows. The Go core will use native PDFium by default. An optional add-on will bundle Python and PyMuPDF Layout for advanced layout analysis.

## Start here

Follow the [engineering workflow](AGENTS.md) for model selection, testing, review and merge ownership.

[DOC-A1 — First development milestone](docs/DOC-A1-pdf-foundation.md) sets the work order and stopping point. Open one local PDF, find a visible passage, then reopen the exact occurrence and highlight it.

## Functional specifications

Start with the researcher's workflow in FRD-0001. The documents below describe planned behavior. IDR-0001 governs technology and deployment.

| Record | Scope | Planning stage |
|---|---|---|
| [FRD-0001 — Product vision and feature inventory](docs/FRD-0001-product-vision.md) | Use cases, project ownership and roadmap | A through D |
| [FRD-0002 — Local PDF workflow](docs/FRD-0002-local-pdf-workflow.md) | Import, validate, render, search and recover | A |
| [FRD-0003 — Scientific document structure](docs/FRD-0003-scientific-structure.md) | Layout, sections, tables, figures, references and OCR | B |
| [FRD-0004 — Evidence and researcher verification](docs/FRD-0004-evidence-verification.md) | Source locators, verification, AI proposals and trust signals | A foundation, C and D extensions |

Only DOC-A1 is active. Later milestones remain proposals.

## Historical references

The original local checkout also contains two historical snapshots from [Nexus Scholar](https://github.com/nexus-scholar/nexus-scholar) at `a1c608a` under `docs/go-rewrite/modules/`. These Python-era notes are optional background and are excluded from the development baseline.
