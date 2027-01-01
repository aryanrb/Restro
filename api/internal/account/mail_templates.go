package account

import "fmt"

// Code purposes (verification_codes.purpose).
const (
	PurposeVerify = "VERIFY"
	PurposeReset  = "RESET"
)

// CodeMail is the subject and plain-text body of a code email for purpose
// (PurposeVerify / PurposeReset) in lang ("ne" = Nepali, anything else English).
// Exported for ConsoleService (operator "resend code").
func CodeMail(purpose, lang, code string) (subject, body string) {
	ne := lang == "ne"
	switch {
	case purpose == PurposeReset && ne:
		return "Restro: पासवर्ड रिसेट कोड",
			fmt.Sprintf("तपाईंको पासवर्ड रिसेट कोड %s हो। यो ३० मिनेटसम्म मान्य छ।\n\nतपाईंले यो अनुरोध गर्नुभएको होइन भने यो इमेल बेवास्ता गर्नुहोस्।\n", code)
	case purpose == PurposeReset:
		return "Restro: password reset code",
			fmt.Sprintf("Your password reset code is %s. It is valid for 30 minutes.\n\nIf you did not ask for this, ignore this email.\n", code)
	case ne:
		return "Restro: इमेल पुष्टि कोड",
			fmt.Sprintf("Restro मा स्वागत छ! तपाईंको इमेल पुष्टि कोड %s हो। यो ३० मिनेटसम्म मान्य छ।\n", code)
	default:
		return "Restro: confirm your email",
			fmt.Sprintf("Welcome to Restro! Your email confirmation code is %s. It is valid for 30 minutes.\n", code)
	}
}
