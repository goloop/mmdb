# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.0.1] - 2026-12-29

### Changed
- Lookups walk the search tree without recording the path. The path is
  kept, and a cycle told from a shared node, only when node numbers do not
  grow along the way. A lookup is about a fifth faster and a miss more than
  twice as fast.

## [1.0.0] - 2026-12-09

First release.

### Added
- `Open` (memory-mapped where available) and `FromBytes`, `Close` and
  `Metadata`.
- `Country`, `LookupString`, `LookupStringMap` and `Lookup`.
- Bounds checks and per-lookup decoding limits.
