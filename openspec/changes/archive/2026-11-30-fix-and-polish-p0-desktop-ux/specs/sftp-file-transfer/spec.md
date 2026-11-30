## ADDED Requirements

### Requirement: Consistent descendant blocking on duplicate-target directory collisions
When planning a batch upload or download encounters a directory whose target path collides with an earlier item in the same batch, the planner SHALL mark that directory failed and SHALL mark all of its descendant items blocked so preview results match execution behavior.

#### Scenario: Case-colliding or same-basename directories block descendants during planning
- **WHEN** a batch plan includes two directories resolving to the same target path (such as case-colliding remote directories on macOS/Windows or two local directories with the same basename)
- **THEN** the second directory SHALL be marked with a duplicate-target issue and all of its children SHALL be marked blocked rather than presented as valid transfers or overwrite conflicts
