# The model listing is built in Go, from the disk

arduino-app-cli used to learn the install status of curated models and find user models (HF) by starting the models-downloader listing container (`list_models.sh`) and parsing its JSON. It now scans the models directory itself, because a container start for every listing was the main cost of answering a model query. The handler containers still write the files the scan reads (the `.download` marker, the `.arduino_metadata.yaml` record, the GGUF layout), so the scan follows their rules: the id rules of `gguf_naming.py` in particular, or a model that was just downloaded would not be found under the id its download reported.

## Considered options

- **Keep the container.** Correct by construction, but every listing paid for a container start.
- **Read the `models.yaml` cache the container writes.** It is cheap and cannot drift, but it is only as fresh as the last action that wrote it. We chose not to depend on it.
- **Port the listing to Go (chosen).** Only the fields Go consumes are ported. The outdated check, `size_mb`, `path`, `platform` and `model_type` are not, because nothing reads them.

## Consequences

- No fallback to the container: the `listing:` key of `models-handlers.yaml` is ignored and its image is no longer pulled.
- `list_models.py` in app-bricks-py stays the description of the on-disk format. A change there to the marker, the record or the GGUF naming needs the same change here.
- Disk sizes are rounded to two decimals of MiB, as the container reported them, so a listing reads the same before and after the switch.
