## ADDED Requirements

### Requirement: Short local fault checks
The local suite SHALL verify acquisition isolation, retry timing, persisted recovery and mapping integrity without claiming continuous endurance.

#### Scenario: Device outage during polling
- **WHEN** two simulated links stop responding
- **THEN** healthy polling links retain full coverage with maximum silence below three scans and all links recover fresh values

#### Scenario: Repeated persistence failure
- **WHEN** the next history batch fails during fast draining
- **THEN** retry starts at twice the configured flush interval subject to its cap
- **AND** consecutive alarm persistence retries wait 100, 200 and then 400 milliseconds until success or cancellation

#### Scenario: Offline restore
- **WHEN** the restored application starts
- **THEN** the point, published screen identity, version and runtime scene match their pre-backup references

#### Scenario: Ambiguous import or hidden target
- **WHEN** multiple source paths target a single group
- **THEN** the importer does not attach a guessed symbol identity
- **AND** a target removed from the visible selection cannot be submitted from the mapping form
