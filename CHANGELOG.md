# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a
Changelog](https://keepachangelog.com/en/1.0.0/).

## [Unreleased]

### Fixed

- Prefix every individual error with `error: ` when multiple errors occur across multiple directories

## [v0.2.0] - 2026-12-31

### Added

- `clean --keep` (`STAMPY_KEEP`) option to keep N copies of inactive (old) digests

### Changed

- Default `clean` to `--keep 2` and `--older-than 1h` to protect against deploy timing issues out of the box

### Fixed

- When cleaning with `--older-than`, group digested files with their compressed files so they're always kept or deleted together

## [v0.1.1] - 2026-12-29

### Fixed

- Copy original source files to `--output` when it differs from the input directory

## [v0.1.0] - 2026-12-28

### Added

- Everything!

[Unreleased]: https://github.com/nickjj/stampy/compare/v0.2.0...HEAD
[v0.2.0]: https://github.com/nickjj/stampy/compare/v0.1.1...v0.2.0
[v0.1.1]: https://github.com/nickjj/stampy/compare/v0.1.0...v0.1.1
[v0.1.0]: https://github.com/nickjj/stampy/releases/tag/v0.1.0
