# terminal-screenshot Specification

## ADDED Requirements

### Requirement: Cell-region cropping and scaling for terminal screenshots
The system SHALL support `--region <col>,<row>,<w>,<h>` (0-based cell coordinates) and `--scale <factor>` on screenshot-producing commands so agents can capture a cropped sub-rectangle of the terminal grid (such as a dialog or status bar) and scale the resulting PNG image dimensions.

#### Scenario: Cropping a screenshot to a specific cell region and scaling it up
- **WHEN** an agent runs `taimux capture ui --screenshot /tmp/dialog.png --region 10,5,40,12 --scale 2` on a 120x36 session
- **THEN** the system renders only the `40x12` cell sub-grid starting at `(10, 5)` and scales the output PNG dimensions by 2x
