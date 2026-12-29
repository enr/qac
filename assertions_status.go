package qac

import (
	"fmt"
)

func (a *StatusAssertion) verify(context planContext) AssertionResult {
	result := AssertionResult{
		description: fmt.Sprintf(`status for %s`, context.commandResult.execution),
	}
	commandErrorIsAcceptable := false
	commandResult := context.commandResult
	if commandResult.notStarted {
		// There is no exit code to check.
		result.addInfraError(fmt.Errorf("command not started: %w", commandResult.err))
		return result
	}
	if a.GreaterThan != nil {
		if commandResult.exitCode <= *a.GreaterThan {
			result.addErrorf(`exit code: expected greater than %d, got %d`, *a.GreaterThan, commandResult.exitCode)
		}
		commandErrorIsAcceptable = true
	}
	if a.LessThan != nil {
		if commandResult.exitCode < 0 {
			result.addErrorf(`exit code: expected less than %d, but the command was terminated: %v`, *a.LessThan, commandResult.err)
		} else if commandResult.exitCode >= *a.LessThan {
			result.addErrorf(`exit code: expected less than %d, got %d`, *a.LessThan, commandResult.exitCode)
		}
		commandErrorIsAcceptable = true
	}
	if a.EqualsTo != nil {
		if commandResult.exitCode != *a.EqualsTo {
			result.addErrorf(`exit code: expected %d, got %d`, *a.EqualsTo, commandResult.exitCode)
		}
		commandErrorIsAcceptable = commandErrorIsAcceptable || *a.EqualsTo > 0
	}
	if commandResult.err != nil && !commandErrorIsAcceptable && result.Success() {
		result.addErrorf(`command execution error: %v`, commandResult.err)
	}
	return result
}
