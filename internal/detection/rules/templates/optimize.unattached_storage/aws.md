## Investigate
- In the Amazon EC2 console, open the volume {{.Subject}} and check its state and its tags.
- In AWS CloudTrail, find the DetachVolume event of {{.Subject}}.
## Change
- Take a snapshot before you delete the volume.
- Delete the volume {{.Subject}}. Move the snapshot to the archive tier if you keep it for a long time.
