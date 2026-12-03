# Spec Delta

## MODIFIED Requirements

### Requirement: Recoverable event and frame publication
An acknowledged recording event SHALL reference an existing fully published frame if a frame is present. After an interrupted commit, the next writer SHALL recover the valid committed timeline before assigning another sequence number. Corrupt interior events SHALL be reported rather than silently skipped. A background sampler SHALL detach from the invoking `start` process group to keep capturing changes, and stopping or rolling back a recorded session SHALL stop and join it before returning.

#### Scenario: Writer exits during commit
- **WHEN** a recording writer exits after frame creation or during the final event append
- **THEN** reopening preserves prior committed entries, discards or quarantines an incomplete tail, and cannot reuse an already committed event's frame path

#### Scenario: Background sampler survives start exit
- **WHEN** `taimux start --record` exits in a caller that reaps its process group and the session screen subsequently changes without another `taimux` command
- **THEN** the detached background sampler remains alive and records the updated viewport frame automatically

#### Scenario: Session termination joins background sampler
- **WHEN** a recorded session is terminated via `kill`, `kill --all`, or emergency watch termination
- **THEN** the background sampler stops and completes any in-flight commit before termination returns, and no further files or events are written to the run directory afterward

#### Scenario: Startup rollback stops any started sampler
- **WHEN** recorded session startup fails after initializing or starting the recording sampler
- **THEN** startup rollback stops and joins the sampler before removing the partial run directory so cleanup succeeds without leaving stray files
