# FRD-0001 — Product vision and feature inventory

**Status** — Agreed direction for planning. No feature is claimed as shipped. [IDR-0001](IDR-0001-pdf-foundation.md) records the engine decision and prototype limitations.

## Researcher outcome

A reviewer who finds a claim in a paper should be able to show a colleague exactly where it came from, including the document version, physical page and visible passage. The original page must remain inspectable when extraction is incomplete or two tools disagree.

The first useful journey is short. Open a local paper, search for a phrase, inspect the surrounding page, select the correct occurrence and reopen that selection after restarting. This journey must work offline without a model, provider account or Nexus workspace.

## Where this fits in Nexus Scholar

The application currently supports planning, protocol approval, search, reference collection and title/abstract screening. The proposed extension continues from a screened study through local document attachment, full-text eligibility, verified evidence and eventual synthesis.

| Owner | Responsibility |
|---|---|
| Scholar Discovery | Find publications, provider identifiers, access leads and retrieval provenance. A link does not establish possession of a PDF. |
| Scholar Corpus | Parse bibliographic exports, group occurrences and expose possible duplicates. File identity cannot decide study membership. |
| Scholar Documents | Inspect authorized document bytes, render pages and return searchable content, locations, processing history and limitations. Remain independently usable. |
| Nexus Scholar | Authorize file access, associate reports with studies, store review data, present evidence and record human decisions, revisions and exports. |

A study can have a preprint, a final paper and a supplement. One report can describe several studies. A repeated import can refer to an existing file while retaining its own source history. Never infer these relationships from the file name, DOI or content hash alone.

## Delivery sequence

| Phase | Researcher task | Proposed scope and exit condition |
|---|---|---|
| A1 | Read and cite one local PDF | [Local workflow](FRD-0002-local-pdf-workflow.md) and [evidence locators](FRD-0004-evidence-verification.md). Reopen the exact visible occurrence or explain why it cannot be verified. |
| A2 | Organize a collection | Folder import, duplicate-file detection, bounded batches and retry. Every selected file has an accountable outcome after interruption. |
| B | Navigate scientific structure | [Scientific structure](FRD-0003-scientific-structure.md). Evaluate sections, reading order, figures, tables, references and OCR independently. Enable only capabilities that pass their own checks. |
| C | Compare findings across studies | Optional questions, protocol-driven extraction and an evidence matrix. Every proposed value has a source or an explicit unresolved status. Researchers approve interpretations. |
| D | Investigate reliability | Explore corrections, retractions, disclosures, reproducibility and bias assessment. Each signal needs its own provenance and validation. |

A1 precedes batch processing. Advanced extraction depends on reliable source return. Phases C and D describe future product opportunities, not commitments to implement every service inside this library.

## Example review

A researcher asks which weed segmentation studies tested missing spectral bands. The application supplies the included reports. Documents locates passages and table regions. A reviewer distinguishes a measured result from a proposed experiment, records the dataset and metric, and marks a paper with unreadable tables as unresolved. A later comparison can return to each accepted observation. An unsuccessful keyword search alone cannot establish that an experiment was absent.

## Lessons from the Python work

The local acquisition notes and historical evidence plan preserve earlier design ideas. Keep the useful behaviors of source verification, explicit extraction attempts, recovery and traceable quotations. Guard against placeholder success, undocumented fallback, lost page boundaries and stale output. Reproducing the old Python contracts or directory structure is unnecessary.

Revisit lawful open-access resolution and manual association in a separate acquisition proposal. Defer semantic indexing, citation graphs, automatic downloads and synthesis until ownership, research value and failure handling are clear.

## How to judge success

Compare with ordinary PDF reading and manual notes on the same tasks. Measure time to reopen a passage, wrong-page returns, missed visible evidence, correction effort and the researcher's ability to explain an accepted claim. Report errors separately from speed. A faster workflow with more unsupported claims fails the research objective.
