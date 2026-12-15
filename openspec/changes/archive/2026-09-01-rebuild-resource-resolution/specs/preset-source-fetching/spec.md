## ADDED Requirements

### Requirement: A subpath SHALL be selectable from any source that resolves to a directory
The system SHALL apply a subpath selection uniformly to any preset source whose resolved content is a directory, whether that directory is a cloned git repository, an extracted archive, or a local directory.

#### Scenario: Subpath selects within a cloned repository
- **WHEN** a preset source identifies a git repository and selects a subpath
- **THEN** the system resolves the preset to that subdirectory of the clone

#### Scenario: Subpath selects within an extracted archive
- **WHEN** a preset source identifies an archive and selects a subpath
- **THEN** the system resolves the preset to that subdirectory of the extracted
  content

#### Scenario: Subpath selects within a local directory
- **WHEN** a preset source identifies a local directory and selects a subpath
- **THEN** the system resolves the preset to that subdirectory

#### Scenario: Subpath outside the resolved content is rejected
- **WHEN** a preset source selects a subpath that escapes its resolved content
- **THEN** the system rejects the source with an error

### Requirement: Sources SHALL retain revision and subpath syntax
A resource specification SHALL declare a separately selectable revision as
`ref` and the path within resolved content as `subpath`. A Git preset command
line argument SHALL accept an `@ref` suffix. Every preset command line argument
SHALL accept a `#subpath` suffix. Other sources SHALL retain an `@` as part of
their native location.

#### Scenario: Specification declares ref and subpath as fields
- **WHEN** a resource specification declares a git source with a `ref` and a
  `subpath`
- **THEN** the system fetches that revision and resolves to that subdirectory

#### Scenario: Command-line argument accepts the suffix form
- **WHEN** a user supplies a Git preset source with an `@ref` suffix, a
  `#subpath` suffix, or both
- **THEN** the system resolves it identically to a specification declaring the
  same revision and subpath

#### Scenario: At sign remains part of an HTTP or file location
- **WHEN** a user supplies an HTTP or file preset location containing `@`
- **THEN** the system resolves the complete location without interpreting its
  suffix as a separate revision

#### Scenario: Container digest remains part of its image reference
- **WHEN** a resource location identifies a container image by an `@digest`
- **THEN** the container source receives the complete digest-qualified image
  reference

#### Scenario: Ref on a relative local path selects a revision of the repository there
- **WHEN** a preset's resource specification declares a relative local path to a
  git repository with a `ref`
- **THEN** the system resolves the resource to the content at that revision

#### Scenario: Ref on a source that is not git is rejected
- **WHEN** a resource declares a `ref` on a directory, an archive, a remote
  archive, or a container image
- **THEN** the system rejects it with an error stating that a ref applies only
  to git repositories

## REMOVED Requirements

### Requirement: Statically defined archive resources require a checksum
**Reason**: A checksum is optional for every artifact. A build warns about each
artifact that is not pinned to fixed content instead.
**Migration**: None. A specification that declares a checksum keeps working.

### Requirement: Remote archive preset sources without a checksum are always re-fetched
**Reason**: The resource-cache capability specifies re-fetching for every
archive source that cannot be identified.
**Migration**: None.

### Requirement: Local file:// preset sources are handled according to their content kind
**Reason**: The resource-cache capability specifies local filesystem sources.
**Migration**: None.
