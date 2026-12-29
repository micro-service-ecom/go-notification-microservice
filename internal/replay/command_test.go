package replay

import "testing"

func TestExecuteRequiresPreviewReasonAndConfirmation(t *testing.T) {
	const id = "d4011040-46a7-4905-8cc7-1f539c56acb3"
	args := []string{"execute", "--delivery-id", id, "--preview-event", id, "--action-id", id, "--reason", "fixed", "--confirm"}
	if _, err := parse(args); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{1, 3, 5, 7, 9} {
		bad := append(append([]string{}, args[:i]...), args[min(i+2, len(args)):]...)
		if _, err := parse(bad); err == nil {
			t.Fatal("missing", args[i])
		}
	}
}
