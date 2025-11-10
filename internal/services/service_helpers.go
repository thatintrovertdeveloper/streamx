package services

// setServiceUserData is a shared helper to set user data and create filtering pipeline
// Used by TraktService and TMDBService to avoid code duplication
func setServiceUserData(service userDataSetter, ud UserDataInterface) {
	if service == nil {
		return
	}
	service.setUserDataInternal(ud)
}

// userDataSetter is an interface for types that can set user data
type userDataSetter interface {
	setUserDataInternal(UserDataInterface)
}










