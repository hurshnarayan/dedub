package engine

import "testing"

func TestValidateCleanupOutputGuards(t *testing.T) {
	// 1. Valid correction preserves validity without false positives.
	ok := ValidateCleanupOutput(
		"Hey deploy Friday no Monday at 3 PM, never skip migrations, wait for legal sign-off.",
		"Deploy Monday at 3 PM, never skip migrations, and wait for legal sign-off.",
		"en",
	)
	if !ok.Valid {
		t.Fatalf("expected valid correction to pass, got %+v", ok)
	}

	// 2. Runaway repetition loop rejected.
	loop := ValidateCleanupOutput(
		"सुबह के काम पहला ईमेल दूसरा समीक्षा तीसरा नोट्स",
		"सुबह के काम:\n1. सुबह के काम:\n1. सुबह के काम:\n1. सुबह के काम:\n1. सुबह के काम:",
		"hi",
	)
	if loop.Valid {
		t.Fatalf("expected runaway loop to fail validation")
	}

	// 3. Dropped prohibition ("mat" / "never" / "without") caught.
	droppedNeg := ValidateCleanupOutput(
		"Bhai please production config ko commit mat karna aur bina review merge mat karo.",
		"Bhai, please production config ko commit kar do.",
		"hinglish",
	)
	if droppedNeg.Valid {
		t.Fatalf("expected dropped negation to fail validation")
	}

	// 4. Invented literal digits when no spoken numbers exist caught.
	badNum := ValidateCleanupOutput(
		"Upgrade package to v0.10.0 and keep 30s timeout.",
		"Upgrade package to v0.10.2 and keep 30s timeout.",
		"en",
	)
	if badNum.Valid {
		t.Fatalf("expected invented version digit to fail validation")
	}

	// 5. Severe unwanted summarization when no correction cues exist caught.
	sum := ValidateCleanupOutput(
		"First check the existing authentication implementation because I think there might be something wrong with the refresh token logic and once you figure that out fix it carefully adding unit tests for expired tokens and concurrent requests.",
		"Check authentication and add tests.",
		"en",
	)
	if sum.Valid {
		t.Fatalf("expected severe unwanted summarization to fail validation")
	}

	// 6. False-positive regression guards: "never mind" correction cue, Hinglish ordinals -> list digits, and casual "Sure, ..." imperative.
	neverMind := ValidateCleanupOutput(
		"Did the piano tuner leave an invoice on—never mind I see his receipt pinned by the fridge.",
		"I see his receipt pinned by the fridge.",
		"en",
	)
	if !neverMind.Valid {
		t.Fatalf("expected 'never mind' correction not to trigger dropped_negation, got %+v", neverMind)
	}
	ordinals := ValidateCleanupOutput(
		"weekend trip packing list pehla flashlight doosra mosquito spray teesra rain poncho",
		"Weekend trip packing list:\n1. Flashlight\n2. Mosquito spray\n3. Rain poncho",
		"hinglish",
	)
	if !ordinals.Valid {
		t.Fatalf("expected Hinglish ordinals formatted as numbered list to pass validation, got %+v", ordinals)
	}
	casualSure := ValidateCleanupOutput(
		"sure drop the signed lease copy in the oak desk tray",
		"Sure, drop the signed lease copy in the oak desk tray.",
		"en",
	)
	if !casualSure.Valid {
		t.Fatalf("expected casual 'Sure, drop...' not to trigger qa_leak_prefix, got %+v", casualSure)
	}
	realLeak := ValidateCleanupOutput(
		"What is the difference between a mutex and a semaphore?",
		"Sure, here is the difference between a mutex and a semaphore.",
		"en",
	)
	if realLeak.Valid {
		t.Fatalf("expected genuine assistant QA leak to fail validation")
	}

	// 7. Direct declarative answers replacing dictated questions (Examples B & C) rejected.
	directAnsB := ValidateCleanupOutput("How are kids at work?", "Kids at work are doing well.", "en")
	if directAnsB.Valid {
		t.Fatalf("expected direct declarative answer to question to fail validation")
	}
	directAnsC := ValidateCleanupOutput("How are kids at work? How is mummy? How is Bunty?", "They're fine. Mummy is fine. Bunty is fine.", "en")
	if directAnsC.Valid {
		t.Fatalf("expected multi-question answer replacement to fail validation")
	}
	hiCorrMat := ValidateCleanupOutput(
		"यह संदेश वित्त विभाग को भेजो नहीं कानूनी टीम को नहीं दोनों में से किसी को मत भेजना सीधा ऑडिट प्रमुख को भेज दो।",
		"यह संदेश सीधा ऑडिट प्रमुख को भेज दो।",
		"hi",
	)
	if !hiCorrMat.Valid {
		t.Fatalf("expected Hindi self-correction cancelling both prior recipients not to trigger dropped_negation, got %+v", hiCorrMat)
	}
}
