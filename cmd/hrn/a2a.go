package main

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
)

const localAgentCard = `{
  "name": "HRN",
  "description": "Local authenticated fixture task status over a private process pipe.",
  "version": "0.1",
  "supportedInterfaces": [
    {
      "url": "urn:hrn:a2a:local",
      "protocolBinding": "urn:hrn:binding:stdio",
      "protocolVersion": "1.0"
    }
  ],
  "capabilities": {},
  "defaultInputModes": [
    "application/json"
  ],
  "defaultOutputModes": [
    "text/plain"
  ],
  "skills": [
    {
      "id": "fixture-status",
      "name": "Fixture status",
      "description": "Read the terminal state of the demo fixture.",
      "tags": [
        "status"
      ]
    }
  ]
}`
const localDemoTask = `{
  "id": "demo",
  "contextId": "demo-context",
  "status": {
    "state": "TASK_STATE_COMPLETED",
    "message": {
      "messageId": "demo-completed",
      "role": "ROLE_AGENT",
      "taskId": "demo",
      "contextId": "demo-context",
      "parts": [
        {
          "text": "Fixture complete."
        }
      ]
    }
  }
}`

func a2aLocal(key string, input io.Reader, output io.Writer) error {
	const limit = 4096
	denied := errors.New("a2a: authentication required")
	if len(key) < 32 {
		return denied
	}
	data, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil || len(data) > limit {
		return errors.New("a2a: invalid request")
	}
	var req struct {
		Token     string `json:"token"`
		Operation string `json:"operation"`
		ID        string `json:"id"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		return errors.New("a2a: invalid request")
	}
	if subtle.ConstantTimeCompare([]byte(key), []byte(req.Token)) != 1 {
		return denied
	}
	var response string
	switch {
	case req.Operation == "Card" && req.ID == "":
		response = localAgentCard
	case req.Operation == "GetTask" && req.ID == "demo":
		response = localDemoTask
	default:
		return errors.New("a2a: unknown operation or task")
	}
	_, err = io.WriteString(output, response+"\n")
	return err
}
