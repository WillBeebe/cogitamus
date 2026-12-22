# A song without a map

The source is the existing synthetic score. Only the referee has its labels.
The audio front end and cue matcher were developed on this fixture, so this
is a mechanism test. Treat other scores and real video as separate studies.

1. Send only calibrated, silent 640 × 80 gray frames at 50 fps, seed 1101,
   to an organizer with zero nodes. It finds attacks and estimates up to six
   decaying partials per attack. The shared instrument uses 20 ms ticks.
2. Keep the first performance of each new event. Reuse it if the duration
   matches and the squared difference between the two rendered signals is at
   most 1% of their mean energy. Intern exact acoustic components. Repeatedly
   factor the most frequent non-overlapping pair of consecutive nodes if it
   occurs twice or more. Favor the earliest on ties. Join the remainder in
   a balanced tree. No supplied tempo, lengths, pitch names or phrase labels.
3. Publish nodes and edges as native count snapshots in a new pool. Terminate
   the organizer. Give an independent player the bundle and its pin in an
   empty working directory. Compare the emitted WAV to the cutting signal
   at zero lag. Also report the original optical read, playback before
   sharing and a second publication with every temporal join reversed.
   Missing or damaged memory must fail before emitting the WAV header.
4. Give the cue matcher the player's output and unlabeled optical excerpts
   from camera 2151 with changed optics at nominal speed. Test distinct
   locations, both copies of the recurring passage, longer disambiguating
   cues and a different record. Record every abstention. The matcher
   scans the song in 20 ms increments. It sees no playhead or answer key.
