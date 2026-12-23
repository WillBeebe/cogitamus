# Local Nexum packet experiment

This package measures direct Nexum v3.7.0 transcript packets. It uses the live packet builder and a separate verifier. The two endpoints exchange JSON in memory. A local sender key is generated once per session, and the receiver is given the public key directly. The experiment uses no real account or network connection.

## Units and boundaries

- Each Sign call accepts a different payload size. Nexum sets a nominal 4,096-byte default and a strict 65,536-byte maximum for the packet payload. This session sets the maximum explicitly. The application can impose smaller limits per call.
- Include all codec headers, padding, resets and updates in the payload. The signed JSON record grows by base64 expansion and metadata. In a typical test run a 4,096-byte payload produced 5,963 JSON bytes. Timestamp precision and sequence numbers change the result. Count the actual returned lengths.
- A payload budget of 4,096 bytes does not imply a 4,096-byte limit on serialized JSON. A link with a strict JSON budget needs room for 4 × ceil(payload bytes / 3) plus metadata. With this profile's nine-byte stream ID, a 9-digit fractional timestamp and seven decimal sequence digits, reserve 510 bytes for metadata. This bound applies to the sender in this package only. The application must check the actual frame length before transmitting it.
- This session uses the transcript kind, a fixed stream label, a fresh key per session, and zero total packets to request live sequencing. It is separate from the signed Fari nibble path over Comlink. No additional Fari dialogue, Comlink, channel negotiation, encryption, socket framing, network delay or acknowledgement is included.
- Open decodes the frame and calls VerifyNext before exposing bytes. Deliver records exactly in order. Do not use unauthenticated metadata for dictionary updates. Retain deterministic sender and receiver state across records. A gap requires the missing signed record or a new session with an agreed reset.
- Seal finalizes one nonempty session and verifies its signed summary at the receiver. Treat output as provisional until this step succeeds. Include the returned seal length when counting the stream. A failed seal is terminal. Time this operation separately or include it on the final packet.
- Nexum caps a stream at 1,048,576 packets. Both builder and verifier retain data for finalization, so memory grows with stream length. Use shorter sessions with a defined rotation policy in long-running applications. The maximum packet rate and latency are workload-dependent.

Run `go test -count=1 -v ./lab/living/transport` from the lab root. The tests cover variable sizes, invalid length, malformed records, unexpected sender, modified payload, sequence gaps, replays, incomplete transcripts and terminal state.
