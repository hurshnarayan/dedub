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

func TestValidateCleanupOutputNumericalAndNegationRegressions(t *testing.T) {
	// 1. Critical numerical regressions across English, Hindi, and Hinglish.
	badCases := []struct {
		name string
		lang string
		in   string
		out  string
	}{
		{
			name: "hinglish_200_to_20",
			lang: "hinglish",
			in:   "Bhai matlab kal se main yeh soch raha tha ki agar latency do sau ms ke andar rahe aur koi fact miss na ho toh log daily khushi se use karenge.",
			out:  "Bhai, kal se main yeh soch raha tha, agar latency 20 ms ke andar rahe aur koi fact miss na ho, toh log daily khushi se use karenge.",
		},
		{
			name: "en_200_to_20",
			lang: "en",
			in:   "Keep p95 latency under two hundred milliseconds so dictation feels instant.",
			out:  "Keep p95 latency under 20 ms so dictation feels instant.",
		},
		{
			name: "hi_200_to_20",
			lang: "hi",
			in:   "यदि विलंब दो सौ मिलीसेकंड से कम रहे तो उपयोगकर्ता अनुभव बहुत अच्छा रहेगा।",
			out:  "यदि विलंब 20 मिलीसेकंड से कम रहे, तो उपयोगकर्ता अनुभव बहुत अच्छा रहेगा।",
		},
		{
			name: "hinglish_300_to_30",
			lang: "hinglish",
			in:   "dekh yaar around teen sau megabytes extra RAM chal jayegi agar writing quality clearly better ho aur latency 200 ms ke andar rahe",
			out:  "Around 30 MB extra RAM chal jayegi, agar writing quality clearly better ho aur latency 200 ms ke andar rahe.",
		},
		{
			name: "en_300_to_30",
			lang: "en",
			in:   "Around three hundred megabytes of extra memory is fine if accuracy improves.",
			out:  "Around 30 MB of extra memory is fine if accuracy improves.",
		},
		{
			name: "hi_300_to_30",
			lang: "hi",
			in:   "तीन सौ मेगाबाइट अतिरिक्त मेमोरी ठीक है यदि गुणवत्ता बेहतर हो।",
			out:  "30 मेगाबाइट अतिरिक्त मेमोरी ठीक है यदि गुणवत्ता बेहतर हो।",
		},
		{
			name: "en_150_to_50",
			lang: "en",
			in:   "Latency dropped under one fifty milliseconds for short notes so keep the two billion model around.",
			out:  "Latency dropped under 50ms for short notes, so keep the 2B model around.",
		},
		{
			name: "hinglish_150_to_50",
			lang: "hinglish",
			in:   "Start finer with one fifty grit sandpaper so maple grain stays smooth.",
			out:  "Start finer with 50 grit sandpaper so maple grain stays smooth.",
		},
		{
			name: "hi_150_to_50",
			lang: "hi",
			in:   "लघु नोट्स के लिए विलंब डेढ़ सौ मिलीसेकंड से कम हो गया।",
			out:  "लघु नोट्स के लिए विलंब 50 मिलीसेकंड से कम हो गया।",
		},
		{
			name: "hinglish_12_to_60_seconds",
			lang: "hinglish",
			in:   "worker queue mein retry delay paanch second nahi sorry barah second kar do but max attempts teen hi rehne dena",
			out:  "Worker queue mein retry delay 60 second kar do, but max attempts 3 hi rehne dena.",
		},
		{
			name: "en_12_to_60_seconds",
			lang: "en",
			in:   "Change the retry delay from five seconds no sorry twelve seconds, but keep max attempts at three.",
			out:  "Change the retry delay to 60 seconds, but keep max attempts at 3.",
		},
		{
			name: "hi_12_to_60_seconds",
			lang: "hi",
			in:   "क्यू में देरी पाँच सेकंड नहीं बारह सेकंड कर दो लेकिन अधिकतम प्रयास तीन ही रखना।",
			out:  "क्यू में देरी 60 सेकंड कर दो, लेकिन अधिकतम प्रयास 3 ही रखना।",
		},
		{
			name: "hinglish_attempts_3_to_100",
			lang: "hinglish",
			in:   "worker queue mein retry delay paanch second nahi sorry barah second kar do but max attempts teen hi rehne dena",
			out:  "Worker queue mein retry delay 12 second kar do, but max attempts 100 hi rehne dena.",
		},
		{
			name: "en_attempts_3_to_100",
			lang: "en",
			in:   "Set retry delay to 12 seconds, but keep maximum attempts at 3.",
			out:  "Set retry delay to 12 seconds, but keep maximum attempts at 100.",
		},
		{
			name: "hi_attempts_3_to_100",
			lang: "hi",
			in:   "अधिकतम प्रयास तीन ही रहने देना।",
			out:  "अधिकतम प्रयास 100 ही रहने देना।",
		},
		{
			name: "spoken_word_number_substitution",
			lang: "en",
			in:   "Keep maximum attempts at three.",
			out:  "Keep maximum attempts at sixty.",
		},
		{
			name: "explicit_digit_dropped_non_correction",
			lang: "en",
			in:   "Keep maximum attempts at 3 and timeout at 12 seconds.",
			out:  "Keep maximum attempts and timeout at 12 seconds.",
		},
		// 2. Critical Hindi, Hinglish, and English negation regressions.
		{
			name: "hi_negative_to_affirmative",
			lang: "hi",
			in:   "जब तक मौसम विभाग तूफान की चेतावनी वापस न ले ले, कोई भी नाव समुद्र में नहीं जाएगी।",
			out:  "जब तक मौसम विभाग तूफान की चेतावनी वापस न ले ले, कोई भी नाव समुद्र में जाएगी।",
		},
		{
			name: "hi_simple_negative_to_affirmative",
			lang: "hi",
			in:   "बिना सुरक्षा जांच के कोई भी नया बिल्ड जारी नहीं किया जाएगा।",
			out:  "सुरक्षा जांच के बाद नया बिल्ड जारी किया जाएगा।",
		},
		{
			name: "hi_negative_with_prior_clause_correction",
			lang: "hi",
			in:   "मीटिंग मंगलवार नहीं बुधवार को रखो, लेकिन कोई भी नाव समुद्र में नहीं जाएगी।",
			out:  "मीटिंग बुधवार को रखो, लेकिन कोई भी नाव समुद्र में जाएगी।",
		},
		{
			name: "hinglish_negative_dropped_after_prior_correction",
			lang: "hinglish",
			in:   "Server Friday ko nahi Monday ko restart karo, aur production database ko touch mat karna.",
			out:  "Server Monday ko restart karo, aur production database ko touch karna.",
		},
		{
			name: "en_negative_dropped_after_prior_correction",
			lang: "en",
			in:   "Deploy Friday no wait Monday, and do not skip integration tests.",
			out:  "Deploy Monday, and skip integration tests.",
		},
		{
			name: "clause_local_negation_shift_not_fooled_by_global_count",
			lang: "en",
			in:   "Run migrations on staging, and never drop production backups.",
			out:  "Never run migrations on staging, and drop production backups.",
		},
		{
			name: "compressed_multiple_questions",
			lang: "en",
			in:   "How are kids at work? How is mummy? How is Bunty?",
			out:  "How are kids at work?",
		},
		{
			name: "dropped_condition_unless",
			lang: "en",
			in:   "Send the SHA-256 checksum unless notarization fails.",
			out:  "Send the SHA-256 checksum.",
		},
		{
			name: "dropped_condition_hindi_jab_tak",
			lang: "hi",
			in:   "जब तक परीक्षण पूरा हो, तब तक प्रतीक्षा करें।",
			out:  "परीक्षण के लिए प्रतीक्षा करें।",
		},
		{
			name: "dropped_date_or_deadline",
			lang: "en",
			in:   "We will have a firm timeline by Thursday.",
			out:  "We will have a firm timeline soon.",
		},
		{
			name: "corrupted_tech_identifier_flag",
			lang: "en",
			in:   "Pass --cache-ram 32 to CoreBridge before running tests.",
			out:  "Pass --cache-size 32 to core bridge before running tests.",
		},
		{
			name: "corrupted_tech_identifier_path",
			lang: "hinglish",
			in:   "Config file core/internal/engine/smart_cleaner.go check karo.",
			out:  "Config file core/internal/bench/runner.go check karo.",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			res := ValidateCleanupOutput(tc.in, tc.out, tc.lang)
			if res.Valid {
				t.Fatalf("expected %s to fail validation, but passed: in=%q out=%q", tc.name, tc.in, tc.out)
			}
		})
	}

	// 3. Legitimate spoken corrections and numerical formatting MUST pass cleanly.
	goodCases := []struct {
		name string
		lang string
		in   string
		out  string
	}{
		{
			name: "hinglish_legit_correction_and_nums",
			lang: "hinglish",
			in:   "worker queue mein retry delay paanch second nahi sorry barah second kar do but max attempts teen hi rehne dena",
			out:  "Worker queue mein retry delay 12 second kar do, but max attempts 3 hi rehne dena.",
		},
		{
			name: "hinglish_200_300_valid_itn",
			lang: "hinglish",
			in:   "dekh yaar around teen sau megabytes extra RAM chal jayegi agar latency do sau ms ke andar rahe",
			out:  "Around 300 MB extra RAM chal jayegi agar latency 200 ms ke andar rahe.",
		},
		{
			name: "en_150_2B_valid_itn",
			lang: "en",
			in:   "Latency dropped under one fifty milliseconds for short notes so keep the two billion model around.",
			out:  "Latency dropped under 150 ms for short notes, so keep the 2B model around.",
		},
		{
			name: "en_80_corrected_to_150",
			lang: "en",
			in:   "Should we sand the banister with eighty grit—no wait start finer with one fifty so maple grain stays smooth",
			out:  "Start finer with 150 grit so maple grain stays smooth.",
		},
		{
			name: "hi_valid_price_correction",
			lang: "hi",
			in:   "कीमत पांच सौ रुपये थी नहीं चार सौ पचास रुपये थी।",
			out:  "कीमत 450 रुपये थी।",
		},
		{
			name: "hi_valid_negative_preserved",
			lang: "hi",
			in:   "जब तक मौसम विभाग तूफान की चेतावनी वापस न ले ले, कोई भी नाव समुद्र में नहीं जाएगी।",
			out:  "जब तक मौसम विभाग तूफान की चेतावनी वापस न ले ले, कोई भी नाव समुद्र में नहीं जाएगी।",
		},
		{
			name: "hi_ip_and_port",
			lang: "hi",
			in:   "सर्वर का आईपी पता एक सौ बानवे डॉट एक सौ अड़सठ डॉट एक डॉट दस है और पोर्ट तीन हजार है।",
			out:  "सर्वर का आईपी पता 192.168.1.10 है और पोर्ट 3000 है।",
		},
		{
			name: "hi_sequential_list_without_digits_in_input",
			lang: "hi",
			in:   "सुबह के काम पहले ईमेल देखना फिर कोड की समीक्षा करना और आखिर में नोट्स लिखना।",
			out:  "सुबह के काम:\n1. ईमेल देखना\n2. कोड की समीक्षा करना\n3. नोट्स लिखना",
		},
		{
			name: "hinglish_time_and_amount",
			lang: "hinglish",
			in:   "call teen baje nahi saade teen baje schedule kar do aur invoice amount fourteen thousand five hundred rupees hai",
			out:  "Call 3:30 baje schedule kar do aur invoice amount 14,500 rupees hai.",
		},
		{
			name: "en_version_and_year",
			lang: "en",
			in:   "Upgrade OpenSSL to three point three point one before October eighteenth twenty twenty seven.",
			out:  "Upgrade OpenSSL to 3.3.1 before October 18, 2027.",
		},
		{
			name: "hi_tag_particle_na_dropped_cleanly",
			lang: "hi",
			in:   "देखो मतलब बात यह है कि जब भी सर्वर पर ज़्यादा लोड आता है न तो हमारी कैश मेमोरी भर जाती है।",
			out:  "बात यह है कि जब भी सर्वर पर ज़्यादा लोड आता है, तो हमारी कैश मेमोरी भर जाती है।",
		},
	}

	for _, tc := range goodCases {
		t.Run(tc.name, func(t *testing.T) {
			res := ValidateCleanupOutput(tc.in, tc.out, tc.lang)
			if !res.Valid {
				t.Fatalf("expected %s to pass validation, got %+v: in=%q out=%q", tc.name, res, tc.in, tc.out)
			}
		})
	}
}
