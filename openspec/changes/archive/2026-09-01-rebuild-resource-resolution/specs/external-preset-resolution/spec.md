## MODIFIED Requirements

### Requirement: Plain preset name resolves to an embedded preset
A preset argument SHALL be matched against the binary's embedded preset catalog before being treated as a location. A plain identifier (no URI scheme, no filesystem path separators) naming an embedded preset SHALL resolve to it and SHALL NOT trigger any external fetch, even when a directory of the same name exists in the working directory.

#### Scenario: Known embedded name uses embedded asset
- **WHEN** the user passes a plain name that matches an embedded preset
- **THEN** the system SHALL use the embedded asset

#### Scenario: Embedded name is not shadowed by a local directory
- **WHEN** the user passes a plain name that matches an embedded preset
- **AND** a directory of the same name exists in the working directory
- **THEN** the system SHALL use the embedded asset

#### Scenario: Unknown plain name returns a descriptive error
- **WHEN** the user passes a plain name that does not match any embedded preset
- **THEN** the system SHALL return an error that includes the unknown name and the list of available embedded preset names

#### Scenario: Unreachable location reports a fetch failure
- **WHEN** the user passes an argument that names no embedded preset
- **AND** the argument carries a URI scheme or resembles a filesystem path
- **THEN** the system SHALL return an error describing why the location could not
  be fetched, rather than listing available preset names

### Requirement: URI-scheme arguments identify external preset sources
A preset argument that begins with a recognised URI scheme (`file://`, `https://`, `http://`, `git://`, `git+https://`, `git+http://`, `git+ssh://`, `git+file://`, or `git@`) SHALL be resolved as an external source and SHALL NOT be matched against the embedded asset catalog, regardless of what the path component contains.

#### Scenario: https:// ending in .git resolves as a git repository
- **WHEN** the user passes an `https://` URL whose path ends with `.git`
- **THEN** the system SHALL resolve the preset by fetching the git repository at that URL

#### Scenario: git:// URL resolves as a git repository
- **WHEN** the user passes a `git://` URL
- **THEN** the system SHALL resolve the preset by fetching the git repository at that URL

#### Scenario: git@ URL resolves as a git repository
- **WHEN** the user passes a `git@` URL
- **THEN** the system SHALL resolve the preset by fetching the git repository at that URL

#### Scenario: http:// URL ending in .git resolves as a git repository
- **WHEN** the user passes an `http://` URL whose path ends with `.git`
- **THEN** the system SHALL resolve the preset by fetching the git repository at that URL

#### Scenario: file:// URI pointing to a directory resolves directly
- **WHEN** the user passes a `file://` URI whose path is a directory
- **THEN** the system SHALL resolve the preset from that directory without copying or caching it

#### Scenario: file:// URI pointing to a supported archive is extracted
- **WHEN** the user passes a `file://` URI whose path is a `.tar.gz`, `.tgz`, or `.zip` file
- **THEN** the system SHALL extract the archive into the local cache and resolve the preset from the extracted contents

#### Scenario: file:// URI pointing to an unsupported file is rejected
- **WHEN** the user passes a `file://` URI whose path is neither a directory nor a supported archive
- **THEN** the system SHALL return an error stating that the path must be a directory or a supported archive file

#### Scenario: https:// URL with a recognised archive extension resolves as a remote archive
- **WHEN** the user passes an `https://` URL whose path ends with a recognised archive extension (`.tar.gz`, `.tgz`, or `.zip`)
- **THEN** the system SHALL resolve the preset by downloading and extracting the archive at that URL

#### Scenario: http:// URL with a recognised archive extension resolves as a remote archive
- **WHEN** the user passes an `http://` URL whose path ends with a recognised archive extension (`.tar.gz`, `.tgz`, or `.zip`)
- **THEN** the system SHALL resolve the preset by downloading and extracting the archive at that URL

#### Scenario: URI scheme takes precedence over embedded catalog
- **WHEN** the user passes a URI whose final path component matches an embedded preset name
- **THEN** the system SHALL use the external source and SHALL NOT use the embedded asset
