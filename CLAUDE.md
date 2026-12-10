# Teachers Calls

The Go service manages media rooms and recording for Teachers. Use `go test ./...` and `go vet ./...` after Go changes. Run the local Docker Compose services and the Go API to verify actual media and recording.

The Teachers API owns user identity, board access and guest admission. The Go service issues scoped media tokens, receives LiveKit events, records to S3 and sends durable updates to Teachers. Keep room names, recording keys and database call IDs correlated. Use the existing LiveKit and FFmpeg packages for capture and rendering. See [README.md](README.md) for the service and worker entry points.
